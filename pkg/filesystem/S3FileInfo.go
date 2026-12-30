package filesystem

import (
	"fmt"
	"github.com/minio/minio-go/v7"
	"os"
	"time"
)

// NewS3FileInfo wraps a MinIO ObjectInfo value as an os.FileInfo implementation.
func NewS3FileInfo(bucket, name string, info minio.ObjectInfo) *S3FileInfo {
	return &S3FileInfo{
		bucket: bucket,
		name:   name,
		info:   info,
	}
}

// S3FileInfo adapts MinIO object metadata to the os.FileInfo interface.
type S3FileInfo struct {
	bucket, name string
	info         minio.ObjectInfo
}

// Name returns the object path formatted as "<bucket>/<name>".
func (sfi *S3FileInfo) Name() string {
	return fmt.Sprintf("%v/%v", sfi.bucket, sfi.name)
}

// Size returns the object length in bytes.
func (sfi *S3FileInfo) Size() int64 {
	return sfi.info.Size
}

// Mode returns placeholder file mode bits for the S3 object.
func (sfi *S3FileInfo) Mode() os.FileMode {
	return 0x700 // todo: return something better
}

// ModTime returns the object's last modification timestamp.
func (sfi *S3FileInfo) ModTime() time.Time {
	return sfi.info.LastModified
}

// IsDir always returns false because S3 objects are flat keys.
func (sfi *S3FileInfo) IsDir() bool {
	return false
}

// Sys always returns nil.
func (sfi *S3FileInfo) Sys() any {
	return nil
}
