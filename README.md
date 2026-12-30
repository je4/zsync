# Zotero Sync (`zsync`)

`github.com/je4/zsync/v2` is a Go toolkit and set of command-line services for synchronizing **Zotero** group libraries between the Zotero Web API (or local Zotero desktop API), a **PostgreSQL** database, and **S3-compatible** (or local) attachment storage. It also includes a REST service for programmatic library updates, a local JSON/attachment backup utility, and several domain-specific database importers.

## Documentation Map

| Document | Description |
| --- | --- |
| [`docs/architecture.md`](docs/architecture.md) | System architecture, sync state machine, sequence diagrams, attachment protocol, and PostgreSQL schema ER diagram. |
| [`cmd/README.md`](cmd/README.md) | CLI reference for all 8 binaries, flags, TOML configuration keys, and REST API endpoints. |
| [`pkg/zotero/README.md`](pkg/zotero/README.md) | Overview of the `pkg/zotero` integration tree and sync contract. |
| [`pkg/zotero/model/README.md`](pkg/zotero/model/README.md) | Zotero object model, JSON compatibility types, and `ItemTypeValidator` schema indexing. |
| [`pkg/zotero/client/README.md`](pkg/zotero/client/README.md) | Zotero HTTP adapter, pagination, rate limiting, local authorization, and file transfer protocol. |
| [`pkg/zotero/storage/README.md`](pkg/zotero/storage/README.md) | PostgreSQL persistence layer (`pgxpool`), named SQL statements, and soft-deletion semantics. |
| [`pkg/zotero/sync/README.md`](pkg/zotero/sync/README.md) | `Syncer` pipeline orchestration and incremental local backups. |
| [`pkg/filesystem/README.md`](pkg/filesystem/README.md) | Storage-agnostic `FileSystem` interface and `LocalFs`, `GitFs`, and `S3Fs` backends. |
| [`pkg/utils/README.md`](pkg/utils/README.md) | Generic slice helpers and the `Set[T]` container. |

## High-Level Architecture

```mermaid
flowchart TB
    subgraph CLI["CLI Applications (cmd/)"]
        SyncCmd[cmd/sync]
        BackupCmd[cmd/backup]
        RestCmd[cmd/rest]
        Importers["Importers\nform2zotero · formlist\nikuvid2zotero · vonarx2zotero\npcb2zotattach"]
    end

    subgraph Core["Shared Packages (pkg/ & info/)"]
        SyncPkg[pkg/zotero/sync]
        ClientPkg[pkg/zotero/client]
        StoragePkg[pkg/zotero/storage]
        ModelPkg[pkg/zotero/model]
        FsPkg[pkg/filesystem]
        UtilsPkg[pkg/utils]
        InfoPkg[info]
    end

    subgraph External["External Systems"]
        Zotero[(Zotero Web API\nor Local Desktop API)]
        PG[(PostgreSQL)]
        S3[(S3 / MinIO\nAttachments)]
        LocalDir[(Local Backup\nDirectory)]
        MySQL[(Legacy / Form\nMySQL DBs)]
    end

    SyncCmd --> SyncPkg
    BackupCmd --> SyncPkg
    RestCmd --> StoragePkg
    RestCmd --> FsPkg
    RestCmd -. optional .-> ClientPkg
    Importers --> StoragePkg
    Importers --> ModelPkg
    Importers --> MySQL

    SyncPkg --> ClientPkg
    SyncPkg --> StoragePkg
    SyncPkg --> FsPkg
    ClientPkg --> ModelPkg
    ClientPkg --> InfoPkg
    StoragePkg --> ModelPkg
    SyncPkg --> ModelPkg
    SyncPkg --> UtilsPkg

    ClientPkg --> Zotero
    StoragePkg --> PG
    FsPkg --> S3
    FsPkg --> LocalDir
```

## Repository Layout

```text
zsync/
├── cmd/
│   ├── sync/            # Primary Zotero <-> PostgreSQL/S3 synchronizer
│   ├── backup/          # Local JSON & attachment backup exporter
│   ├── rest/            # HTTP REST API over PostgreSQL/S3 storage
│   ├── form2zotero/     # Form DB importer (documents + linked attachments)
│   ├── formlist/        # Form DB importer (documents only)
│   ├── ikuvid2zotero/   # IKU video catalog importer
│   ├── vonarx2zotero/   # Von Arx film catalog importer
│   └── pcb2zotattach/   # Legacy attachment URL rewriter
├── configs/
│   └── zoterosync.toml-template
├── data/
│   └── zotero_schema.json
├── docs/
│   └── architecture.md
├── info/                # Build metadata & HTTP User-Agent helper
├── pkg/
│   ├── filesystem/      # LocalFs, GitFs, S3Fs abstraction
│   ├── utils/           # Generic slice utilities and Set[T]
│   └── zotero/
│       ├── client/      # Zotero Web API v3 & local auth client
│       ├── model/       # Domain model, JSON quirks, schema validator
│       ├── storage/     # PostgreSQL persistence via pgx/v5
│       └── sync/        # Syncer orchestration & backup logic
└── syncgroups.sql       # Sample PostgreSQL schema dump for public.syncgroups
```

## Prerequisites

- **Go** matching `go.mod` (`go 1.27`)
- **PostgreSQL** initialized with the zsync schema (`groups`, `syncgroups`, `collections`, `items`, `tags`, `collection_name_hier`, `item_type_hier`, `refresh_item_type_hier()`)
- **S3 / MinIO** object storage (required by `cmd/sync`, `cmd/backup`, and `cmd/rest` for attachment blobs)
- **Zotero API key** (cloud key from `zotero.org/settings/keys`, or interactive local desktop authorization via `Client.AuthorizeLocal`)
- **MySQL** source database (only required for the importer/rewriter tools under `cmd/`)

## Configuration

A starter configuration template is provided in [`configs/zoterosync.toml-template`](configs/zoterosync.toml-template). Copy it and adjust your Zotero endpoint/API key, PostgreSQL DSN, S3 credentials, and backup directory.

```toml
service = "ZoteroSync"
endpoint = "https://api.zotero.org"
apikey = "<your-zotero-api-key>"
loglevel = "INFO"
newgroupactive = true

[backup]
path = "/path/to/backup"
name = "Backup User"
email = "backup@example.org"

[database]
servertype = "postgres"
dsn = "postgres://user:password@localhost/zotero"
connection_max = 5000
schema = "public"

[s3]
endpoint = "localhost:9000"
accessKeyId = "<access-key>"
secretAccessKey = "<secret-key>"
useSSL = false
```

See [`cmd/README.md`](cmd/README.md) for command-specific TOML keys and CLI flags.

## Build & Test

```bash
# Build all packages and binaries
go build ./...

# Run unit tests
go test ./...

# Build a specific command (e.g. sync)
go build -o zsync ./cmd/sync
```

## Quick Start

```bash
# Sync all active groups configured in PostgreSQL syncgroups
go run ./cmd/sync -c configs/zoterosync.toml

# Sync a single group by ID
go run ./cmd/sync -c configs/zoterosync.toml -group 1385802

# Reset cursors and resync a single group from scratch
go run ./cmd/sync -c configs/zoterosync.toml -group 1385802 -clear

# Run the local REST API server
go run ./cmd/rest -c /etc/zotero.toml

# Export local JSON + attachment backups
go run ./cmd/backup -c configs/zoterosync.toml
```

## License

See [`LICENSE`](LICENSE) for licensing details.
