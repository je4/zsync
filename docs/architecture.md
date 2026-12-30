# Architecture

This document describes the architecture, data flows, synchronization protocol, state machines, and database model of **zsync**.

## 1. Layered Package Architecture

zsync separates HTTP transport, domain modeling, database persistence, attachment storage, and synchronization policy so each layer can be tested independently.

```mermaid
flowchart LR
    subgraph Apps["Applications (cmd/)"]
        Sync[cmd/sync]
        Backup[cmd/backup]
        Rest[cmd/rest]
        Imp[Importer CLIs]
    end

    subgraph Orchestration["Orchestration"]
        Syncer[sync.Syncer]
    end

    subgraph Adapters["Adapters"]
        Client[client.Client]
        Storage[storage.Storage]
        FS[filesystem.FileSystem]
    end

    subgraph Domain["Domain & Utilities"]
        Model[model package]
        Info[info.GetUserAgent]
        Utils[utils generics & Set]
    end

    Sync --> Syncer
    Backup --> Syncer
    Rest --> Storage
    Rest --> FS
    Rest -. optional .-> Client
    Imp --> Storage
    Imp --> Model

    Syncer --> Client
    Syncer --> Storage
    Syncer --> FS
    Syncer --> Model

    Client --> Model
    Client --> Info
    Storage --> Model
    Storage --> Utils
```

Key architectural rules:

- `client.Client` and `storage.Storage` **never call each other directly**; `sync.Syncer` coordinates both using `model` types.
- `model` is pure domain logic plus embedded schema validation (`zotero_schema.json`).
- `filesystem.FileSystem` decouples attachment bytes from PostgreSQL metadata.

---

## 2. Synchronization Pipeline (`SyncGroup`)

`Syncer.SyncGroup(ctx, group)` executes five ordered stages and persists updated version cursors (`CollectionVersion`, `ItemVersion`, `TagVersion`) only if all stages succeed.

```mermaid
sequenceDiagram
    autonumber
    participant App as cmd/sync
    participant S as sync.Syncer
    participant DB as storage.Storage<br/>(PostgreSQL)
    participant API as client.Client<br/>(Zotero API)
    participant FS as filesystem.FileSystem<br/>(S3 / MinIO)

    App->>DB: GetGroup / GetGroups
    DB-->>App: model.Group (direction, cursors, syncTags)
    App->>S: SyncGroup(ctx, group)

    rect rgb(235, 245, 255)
        Note over S,API: Stage 1 — SyncCollections
        alt group.CanUpload()
            S->>DB: GetModifiedCollections
            loop each new/modified collection
                alt deleted
                    S->>API: DELETE /groups/{id}/collections/{key}
                else create/update
                    S->>API: POST /groups/{id}/collections (If-Unmodified-Since-Version)
                end
                S->>DB: UpdateCollection (status = synced)
            end
        end
        alt group.CanDownload()
            S->>API: GET /groups/{id}/collections?format=versions&since=...
            S->>DB: GetCollectionVersion (creates incomplete stub if missing)
            loop chunks of 50 keys
                S->>API: GET /groups/{id}/collections?collectionKey=...
                S->>DB: UpdateCollection (status = synced)
            end
        end
        S->>DB: RefreshCollectionNameHier()
    end

    rect rgb(235, 255, 240)
        Note over S,FS: Stage 2 — UploadItems
        alt group.CanUpload()
            S->>API: GetItemVersions(since=0) for latest cursor
            S->>DB: GetModifiedItems
            loop each new/modified item
                alt attachment (imported_file)
                    S->>FS: FileOpenRead(zotero-{groupId}, key)
                    S->>API: UploadAttachment (3-stage protocol)
                end
                S->>API: UpdateItem / DeleteItem
                S->>DB: UpdateItem (status = synced)
            end
            S->>DB: RefreshItemTypeHier()
        end
    end

    rect rgb(255, 248, 230)
        Note over S,FS: Stage 3 — DownloadItems
        alt group.CanDownload()
            loop trashed = true, then false
                S->>API: GetItemVersions(since=ItemVersion, trashed)
                S->>DB: GetItemVersion (creates incomplete stub if missing)
                loop chunks of 50 keys
                    S->>API: GetItemsTrashByKey / GetItemsByKey
                    opt attachment (imported_file)
                        S->>API: DownloadAttachment
                        S->>FS: FilePut(zotero-{groupId}, key, bytes)
                    end
                    S->>DB: UpdateItem (status = synced)
                end
            end
            S->>DB: RefreshItemTypeHier()
        end
    end

    rect rgb(245, 235, 255)
        Note over S,API: Stage 4 — SyncTags
        opt group.CanDownload() && group.SyncTags
            S->>API: GET /groups/{id}/tags?since=...
            S->>DB: CreateTag (ignores pk_tags duplicates)
        end
    end

    rect rgb(255, 235, 235)
        Note over S,API: Stage 5 — SyncDeleted
        S->>API: GET /groups/{id}/deleted?since=...
        S->>DB: DeleteItems / DeleteCollections / DeleteTags
    end

    S->>DB: UpdateGroup (advance version cursors if modified)
```

---

## 3. Sync Direction & Object Status State Machines

### Group `SyncDirection`

```mermaid
flowchart LR
    None["none (0)<br/>No sync"]
    ToCloud["tocloud (1)<br/>Upload only"]
    ToLocal["tolocal (2)<br/>Download only"]
    BothCloud["bothcloud (3)<br/>Bidirectional (cloud master)"]
    BothLocal["bothlocal (4)<br/>Bidirectional (local master)"]
    BothManual["bothmanual (5)<br/>Bidirectional (manual)"]

    ToCloud -->|CanUpload = true| Upload[Upload local changes]
    ToLocal -->|CanDownload = true| Download[Download remote changes]
    BothCloud --> Upload & Download
    BothLocal --> Upload & Download
    BothManual --> Upload & Download
```

### Local Object `SyncStatus` Lifecycle

```mermaid
stateDiagram-v2
    [*] --> new: Created locally<br/>(CreateItem / CreateCollection / REST)
    [*] --> incomplete: Remote key discovered<br/>(GetItemVersion / GetCollectionVersion)

    new --> synced: Uploaded to Zotero<br/>(Syncer)
    incomplete --> synced: Full payload fetched<br/>(DownloadItems / SyncCollections)

    synced --> modified: Updated or soft-deleted locally<br/>(DeleteItem / attachment upload / oldId update)
    modified --> synced: Uploaded or deletion pushed<br/>(Syncer)

    synced --> synced: Newer remote version downloaded
```

---

## 4. Three-Stage Attachment Upload Protocol

Zotero stores attachment binaries outside the metadata API. `Client.UploadAttachment` implements Zotero's three-stage upload handshake:

```mermaid
sequenceDiagram
    autonumber
    participant C as client.Client
    participant Z as Zotero API<br/>(/groups/{id}/items/{key}/file)
    participant Obj as Remote Object Store<br/>(e.g. Amazon S3)

    C->>Z: POST auth (md5, filename, filesize, mtime)<br/>Header: If-None-Match: *
    alt file already exists on server
        Z-->>C: 200 OK {"exists": 1}
        Note over C: Upload skipped, MD5 returned
    else upload required
        Z-->>C: 200 OK {url, contentType, prefix, suffix, uploadKey}
        C->>Obj: POST url (prefix + bytes + suffix)<br/>Content-Type: contentType
        Obj-->>C: 200 / 201 / 204
        C->>Z: POST register (upload=uploadKey)<br/>Header: If-None-Match: *
        Z-->>C: 200 / 204 OK
    end
```

---

## 5. Local Zotero Desktop Authorization

Cloud API keys from `zotero.org/settings/keys` are rejected by the local embedded Zotero desktop HTTP server (`localhost:23119`). Calling `Client.AuthorizeLocal(ctx, appName)` performs an interactive handshake:

```mermaid
sequenceDiagram
    autonumber
    participant C as client.Client
    participant L as Local Zotero Desktop<br/>(localhost:23119)
    participant U as Desktop User

    C->>L: GET / (DetectServerId)
    L-->>C: Header: Zotero-Server-ID
    C->>L: POST /local/authorize (fallback: /keys)<br/>{appName, library:"1", files:"1", notes:"1", write:"1"}
    L->>U: Show interactive permission prompt
    U-->>L: Approve access
    L-->>C: 200 OK {"key": "<local-token>", "remember": true}
    Note over C: Calls SetApiKey(localToken)
```

---

## 6. Rate Limiting & Precondition Handling

`client.Client` honors standard Zotero API v3 flow-control headers:

- **`Retry-After`**: Parsed as either integer seconds or an HTTP date; `CheckRetry` sleeps and signals the caller to retry the request.
- **`Backoff`**: Parsed as integer seconds; `CheckBackoff` sleeps before subsequent requests.
- **`If-Unmodified-Since-Version`**: Sent on write/delete operations. On HTTP `412 Precondition Failed`, `UpdateItem`, `CreateItems`, and `UpdateCollection` refresh `lastModifiedVersion` from the response's `Last-Modified-Version` header and retry.

---

## 7. PostgreSQL Data Model (Inferred from SQL Statements)

The diagram below summarizes the tables, views, and relationships referenced by `pkg/zotero/storage/storageStatements.go` and `syncgroups.sql`.

```mermaid
erDiagram
    groups ||--|| syncgroups : "id"
    groups ||--o{ collections : "library = id"
    groups ||--o{ items : "library = id"
    groups ||--o{ tags : "library = id"
    collections ||--o| collection_name_hier : "key (mat. view)"
    items ||--o| item_type_hier : "key, library"

    groups {
        bigint id PK
        bigint version
        timestamp created
        timestamp modified
        json data
        boolean deleted
        bigint itemversion
        bigint collectionversion
        bigint tagversion
        timestamp gitlab
    }

    syncgroups {
        bigint id PK
        boolean active
        syncdirection direction
        boolean tags
    }

    collections {
        text key PK
        bigint library PK
        bigint version
        text sync
        json data
        json meta
        boolean deleted
        timestamp modified
        timestamp gitlab
    }

    items {
        text key PK
        bigint library PK
        bigint version
        text sync
        json data
        json meta
        boolean trashed
        boolean deleted
        text md5
        text oldid UK
        timestamp modified
        timestamp gitlab
    }

    tags {
        text tag PK
        bigint library PK
        json meta
    }

    collection_name_hier {
        text key
        text name
        text parent
    }

    item_type_hier {
        text key
        bigint library
        text parent
    }
```

## 8. Local Backup Layout (`cmd/backup`)

`Syncer.BackupLocal` writes records into a directory structure rooted at `backup.path`:

```text
<backup.path>/
└── <groupId>/
    ├── group.json
    ├── collections/
    │   └── <collectionKey>.json
    └── items/
        ├── <itemKey>.json
        └── <itemKey>.bin      # Written for attachment items present in S3
```

After each stage succeeds, `gitlab` timestamps on `collections`, `items`, and `groups` are updated to support incremental exports.
