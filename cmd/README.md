# Command-Line Applications (`cmd/`)

The `cmd/` directory contains eight Go binaries: three core operational services (`sync`, `backup`, `rest`) and five domain-specific database importer/rewriter tools.

## Workflow Overview

```mermaid
flowchart LR
    Forms[(MySQL: upload.*)] --> F2Z[form2zotero]
    Forms --> FL[formlist]
    IKU[(MySQL: rfid.source_ikuvid)] --> IKU2Z[ikuvid2zotero]
    VA[(MySQL: rfid.source_von_arx_video)] --> VA2Z[vonarx2zotero]
    HTTP[External Clients] --> REST[rest]

    F2Z --> PG[(PostgreSQL)]
    FL --> PG
    IKU2Z --> PG
    VA2Z --> PG
    PCB[pcb2zotattach] <--> PG
    REST <--> PG
    REST --> S3[(S3 / MinIO)]

    SYNC[sync] <--> PG
    SYNC <--> S3
    SYNC <--> ZOT[(Zotero API)]

    BACKUP[backup] --> PG
    BACKUP --> S3
    BACKUP --> FS[(Local Backup Dir)]
```

## Summary Table

| Command | Config Flag & Default | Purpose | Storage / External Systems |
| --- | --- | --- | --- |
| [`sync`](#cmdsync) | `-c` (`zoterosync.toml` in CWD or next to binary) | Bidirectional/unidirectional Zotero group sync | PostgreSQL, S3, Zotero API |
| [`backup`](#cmdbackup) | `-c` (`/etc/zoterosync.toml`) | Export groups, collections, items & attachments to JSON/binary files | PostgreSQL, S3, local directory |
| [`rest`](#cmdrest) | `-c` (`/etc/zotero.toml`) | HTTP REST API for local Zotero storage & attachment uploads | PostgreSQL, S3, optional Zotero API |
| [`form2zotero`](#cmdform2zotero) | `-c` (`/etc/form2zotero.toml`) | Import form records as `document` items with linked-URL attachments | MySQL (`upload.*`), PostgreSQL |
| [`formlist`](#cmdformlist) | `-c` (`/etc/form2zotero.toml`) | Import form records as `document` items (no attachments) | MySQL (`upload.*`), PostgreSQL |
| [`ikuvid2zotero`](#cmdikuvid2zotero) | `-cfg` (`/etc/mediasrv2.toml`) | Import IKU video catalog into group `2571475` | MySQL (`rfid`, `mediaserver`), PostgreSQL |
| [`vonarx2zotero`](#cmdvonarx2zotero) | `-cfg` (`/etc/mediasrv2.toml`) | Import Von Arx film catalog into group `2604593` | MySQL (`rfid`, `mediaserver`), PostgreSQL |
| [`pcb2zotattach`](#cmdpcb2zotattach) | `-cfg` (`/etc/pcb2zotattach.toml`) | Rewrite legacy FHNW video URLs in group `1624911` | PostgreSQL, MySQL (pinged only) |

---

## `cmd/sync`

Synchronizes active Zotero groups (or a single group via `-group`) between the Zotero Web API, PostgreSQL storage, and S3 attachment storage.

- **Flags:**
  - `-c <path>`: TOML configuration file path (defaults to `zoterosync.toml` in the working directory or alongside the executable).
  - `-group <id>`: Restrict sync to a single positive Zotero group ID.
  - `-clear`: Clear local version cursors for the selected group before syncing.
- **Key TOML config fields:** `service`, `synconly`, `clearbeforesync`, `endpoint`, `apikey`, `logfile`, `loglevel`, `accesslog`, `newgroupactive`, `attachmentfolder`, `groupcacheexpiration`, `[database]` (`servertype`, `dsn`, `connection_max`, `schema`), `[s3]` (`endpoint`, `accessKeyId`, `secretAccessKey`, `useSSL`).
  - *Note:* `Cfg_gitlab` exists in `cmd/sync/config.go` with a misspelled struct tag (`tomal:"gitlab"`) and is not used during sync.

---

## `cmd/backup`

Reads stored groups from PostgreSQL (optionally filtered by `synconly`) and invokes `Syncer.BackupLocal` to write `group.json`, `collections/*.json`, `items/*.json`, and attachment blobs (`items/*.bin`) into `backup.path`.

- **Flags:**
  - `-c <path>`: TOML configuration file path (default: `/etc/zoterosync.toml`).
- **Key TOML config fields:** `service`, `logfile`, `loglevel`, `accesslog`, `synconly`, `groupcacheexpiration`, `[backup]` (`path`, `name`, `email`), `[database]`, `[s3]`.
- **Important note:** `backup.path` must already exist as a directory because it uses `filesystem.NewLocalFs`. Despite legacy field/error names mentioning `gitlab` / `git repo`, no Git or GitLab network operations are performed.

---

## `cmd/rest`

Exposes an HTTP/HTTPS REST server with CORS and access logging over the PostgreSQL-backed Zotero storage and S3 attachment store.

- **Flags:**
  - `-c <path>`: TOML configuration file path (default: `/etc/zotero.toml`).
- **Key TOML config fields:** `service`, `listen`, `tls`, `certchain`, `privatekey`, `endpoint`, `apikey`, `logfile`, `loglevel`, `accesslog`, `newgroupactive`, `attachmentfolder`, `groupcacheexpiration`, `syncsleep`, `[database]`, `[s3]`.

### Registered HTTP Routes

| Method | Path | Handler | Purpose |
| --- | --- | --- | --- |
| `POST` | `/{groupid}/items` | `makeItemCreateHandler` | Create a new item in the group. |
| `GET` | `/{groupid}/items/{key}` | `makeItemGetHandler` | Fetch an item by Zotero key. |
| `DELETE` | `/{groupid}/items/{key}` | `makeItemDeleteHandler` | Soft-delete an item and its descendants recursively. |
| `POST` | `/{groupid}/olditems/{oldid}` | `makeItemCreateHandler` | Create or update an item mapped by legacy `oldid`. |
| `GET` | `/{groupid}/olditems/{oldid}` | `makeItemGetHandler` | Fetch an item by legacy `oldid`. |
| `DELETE` | `/{groupid}/olditems/{oldid}` | `makeItemDeleteHandler` | Soft-delete an item and its descendants by `oldid`. |
| `POST` | `/{groupid}/collections` | `makeCollectionCreateHandler` | Create a collection from the JSON request body. |
| `POST` | `/{groupid}/items/{key}/attachment` | `makeItemAttachmentHandler` | Store the request body in S3 bucket `zotero-{groupid}` and mark the item modified. |

> **Note:** `makeCollectionGetHandler` is implemented in `cmd/rest/handlerCollectionGet.go` for looking up collections by name and optional parent key, but it is not currently registered in `cmd/rest/main.go`.

---

## `cmd/form2zotero`

Imports `upload.type`, `upload.object`, and `upload.metadata` records from a MySQL forms database into PostgreSQL Zotero storage as `document` items. Also reads `upload.master` rows to create/update linked-URL attachment children pointing to media-server URLs. Legacy IDs use object IDs and `<objectID>-<masterID>` pairs.

- **Flags:** `-c` (default `/etc/form2zotero.toml`).
- **Config sections:** `[FormDB]`, `[ZoteroDB]`, `logfile`, `loglevel` (`endpoint`, `apikey`, `[s3]`, `AttachementFolder` are present but unused).

## `cmd/formlist`

Reads the same `upload.*` MySQL tables as `form2zotero` and creates/updates local Zotero `document` items with mapped fields, creators, and tags, **without** creating attachment children.

- **Flags:** `-c` (default `/etc/form2zotero.toml`).
- **Config sections:** Same as `form2zotero`.

## `cmd/ikuvid2zotero`

Imports rows from `rfid.source_ikuvid` into Zotero group `2571475` as `film` items (titles, directors, dates, language, category collections/tags, notes). Queries `master`, `collection` (ID `64`), and `cache` to attach linked-URL video children with duration and dimension notes.

- **Flags:** `-cfg` (default `/etc/mediasrv2.toml`).
- **Config sections:** `[IKUVidDB]`, `[ZoteroDB]`, `logfile`, `loglevel`.

## `cmd/vonarx2zotero`

Imports rows from `rfid.source_von_arx_video` into Zotero group `2604593` as `film` items, creates a child technical note, and links matching `mediaserver` records (collection ID `67`) as attachment children.

- **Flags:** `-cfg` (default `/etc/mediasrv2.toml`).
- **Config sections:** `[VonArxVidDB]`, `[ZoteroDB]`, `logfile`, `loglevel`.

## `cmd/pcb2zotattach`

Scans attachment items in Zotero group `1624911` and rewrites legacy `https://ba14ns21403.fhnw.ch/video/(open|intern)/...` URLs to `/mediasrv/{open|intern}/{token}/master`.

- **Flags:** `-cfg` (default `/etc/pcb2zotattach.toml`).
- **Config sections:** `[ZoteroDB]`, `[MediaserverDB]` (opened and pinged, not queried in current code), `logfile`, `loglevel`.
