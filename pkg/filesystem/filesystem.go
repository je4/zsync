// Package filesystem defines a storage-agnostic abstraction over local
// directories, Git working trees, and S3-compatible object storage.
package filesystem

import (
	"fmt"
	"io"
	"os"
)

// NotFoundError wraps an underlying backend error to indicate that a requested
// file or object does not exist.
type NotFoundError struct {
	err error
}

// Error implements the error interface for NotFoundError.
func (nf *NotFoundError) Error() string {
	return fmt.Sprintf("file not found: %v", nf.err)
}

// IsNotFoundError reports whether err is a *NotFoundError.
func IsNotFoundError(err error) bool {
	_, ok := err.(*NotFoundError)
	return ok
}

// FilePutOptions configures upload and write operations on a FileSystem.
type FilePutOptions struct {
	// Progress is an optional reader used by backends such as S3 to track upload progress.
	Progress io.Reader
	// ContentType is the MIME type stored with the file when supported by the backend.
	ContentType string
}

// FileGetOptions configures download and read operations on a FileSystem.
type FileGetOptions struct {
	// VersionID selects a specific object version when supported by the backend (e.g., S3).
	VersionID string
}

// FileStatOptions configures metadata lookup operations on a FileSystem.
type FileStatOptions struct {
}

// FolderCreateOptions configures folder or bucket creation on a FileSystem.
type FolderCreateOptions struct {
	// ObjectLocking enables object locking when creating a bucket on S3-compatible storage.
	ObjectLocking bool
}

// FileSystem abstracts folder and file operations across storage backends such
// as LocalFs, GitFs, and S3Fs.
type FileSystem interface {
	// FolderExists reports whether folder (or S3 bucket) exists.
	FolderExists(folder string) (bool, error)
	// FolderCreate creates folder (or S3 bucket) with the supplied options.
	FolderCreate(folder string, opts FolderCreateOptions) error
	// FileExists reports whether name exists inside folder.
	FileExists(folder, name string) (bool, error)
	// FileGet reads and returns the entire contents of folder/name.
	FileGet(folder, name string, opts FileGetOptions) ([]byte, error)
	// FilePut writes data to folder/name, creating the folder if necessary.
	FilePut(folder, name string, data []byte, opts FilePutOptions) error
	// FileWrite streams size bytes (or until EOF when size is -1) from r to folder/name.
	FileWrite(folder, name string, r io.Reader, size int64, opts FilePutOptions) error
	// FileRead streams size bytes (or until EOF when size is -1) from folder/name to w.
	FileRead(folder, name string, w io.Writer, size int64, opts FileGetOptions) error
	// FileOpenRead opens folder/name for streaming reads. The caller must close the returned reader.
	FileOpenRead(folder, name string, opts FileGetOptions) (io.ReadCloser, error)
	// FileStat returns os.FileInfo metadata for folder/name.
	FileStat(folder, name string, opts FileStatOptions) (os.FileInfo, error)
	// String returns a human-readable backend location (base path or endpoint URL).
	String() string
	// Protocol returns the URI scheme prefix for the backend (e.g., "file://", "s3://...").
	Protocol() string
}
