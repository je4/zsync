# `filesystem`

The `pkg/filesystem` package provides a storage-agnostic `FileSystem` interface used for Zotero attachment storage and local backups.

## Class Diagram

```mermaid
classDiagram
    class FileSystem {
        <<interface>>
        +FolderExists(folder string) (bool, error)
        +FolderCreate(folder string, opts FolderCreateOptions) error
        +FileExists(folder, name string) (bool, error)
        +FileGet(folder, name string, opts FileGetOptions) ([]byte, error)
        +FilePut(folder, name string, data []byte, opts FilePutOptions) error
        +FileWrite(folder, name string, r io.Reader, size int64, opts FilePutOptions) error
        +FileRead(folder, name string, w io.Writer, size int64, opts FileGetOptions) error
        +FileOpenRead(folder, name string, opts FileGetOptions) (io.ReadCloser, error)
        +FileStat(folder, name string, opts FileStatOptions) (os.FileInfo, error)
        +String() string
        +Protocol() string
    }

    class LocalFs {
        -basepath string
        -logger *logging.Logger
        +NewLocalFs(basepath, logger) (*LocalFs, error)
    }

    class S3Fs {
        -s3 *minio.Client
        -endpoint string
        +NewS3Fs(endpoint, key, secret, useSSL) (*S3Fs, error)
    }

    class GitFs {
        -localFs *LocalFs
        -repo *git.Repository
        +NewGitFs(basepath, logger) (*GitFs, error)
        +Open() error
        +Commit(msg, name, email string) error
    }

    class S3FileInfo {
        -bucket string
        -name string
        -info minio.ObjectInfo
    }

    FileSystem <|.. LocalFs
    FileSystem <|.. S3Fs
    GitFs --> LocalFs : wraps
    S3Fs ..> S3FileInfo : returns
```

## Backends

| Type | File | Backing Store | Notes |
| --- | --- | --- | --- |
| `LocalFs` | `LocalFs.go` | Local OS directory | `NewLocalFs` requires `basepath` to already exist. Returns `file://` as protocol. |
| `S3Fs` | `S3Fs.go` | S3 / MinIO (`minio-go/v7`) | Folders map to S3 buckets; names map to object keys. Returns `*NotFoundError` on HTTP 404 from `FileStat`/`FileGet`. |
| `GitFs` | `GitFs.go` | Git worktree (`go-git/v5`) | Wraps `LocalFs` and stages newly created files automatically via `w.Add`. Call `Commit` to record changes. Note: does not implement `Protocol()`. |

## Errors

- `NotFoundError`: Returned by `S3Fs.FileStat` and `S3Fs.FileGet` when an object does not exist (HTTP 404).
- `IsNotFoundError(err)`: Helper to check whether an error is a `*NotFoundError`.
