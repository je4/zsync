package filesystem

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Fs implements FileSystem backed by an S3-compatible object store (such as
// MinIO). Folders map to S3 buckets and file names map to object keys.
type S3Fs struct {
	s3       *minio.Client
	endpoint string
}

var _ FileSystem = (*S3Fs)(nil)

// NewS3Fs connects to an S3-compatible endpoint using static v4 credentials.
func NewS3Fs(Endpoint string,
	AccessKeyId string,
	SecretAccessKey string,
	UseSSL bool) (*S3Fs, error) {
	// connect to S3 / Minio
	s3, err := minio.New(Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(AccessKeyId, SecretAccessKey, ""),
		Secure: UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot connect to s3 instance: %w", err)
	}
	return &S3Fs{s3: s3, endpoint: Endpoint}, nil
}

// Protocol returns "s3://<endpoint>".
func (fs *S3Fs) Protocol() string {
	return fmt.Sprintf("s3://%s", fs.endpoint)
}

// String returns the S3 endpoint URL string.
func (fs *S3Fs) String() string {
	return fs.s3.EndpointURL().String()
}

// FileStat returns object metadata wrapped as an S3FileInfo. If the object does
// not exist (HTTP 404), it returns a *NotFoundError.
func (fs *S3Fs) FileStat(ctx context.Context, folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	sinfo, err := fs.s3.StatObject(ctx, folder, name, minio.StatObjectOptions{})
	if err != nil {
		// no file no error
		var s3Err minio.ErrorResponse
		if errors.As(err, &s3Err) && s3Err.StatusCode == http.StatusNotFound {
			return nil, &NotFoundError{err: err}
		}
		return nil, fmt.Errorf("cannot get file info for %v/%v: %w", folder, name, err)
	}
	return NewS3FileInfo(folder, name, sinfo), nil
}

// FileExists reports whether the object name exists inside bucket folder.
func (fs *S3Fs) FileExists(ctx context.Context, folder, name string) (bool, error) {
	_, err := fs.FileStat(ctx, folder, name, FileStatOptions{})
	if err != nil {
		// no file no error
		if IsNotFoundError(err) {
			return false, nil
		}
		return false, fmt.Errorf("cannot get file info for %v/%v: %w", folder, name, err)
	}
	return true, nil
}

// FolderExists reports whether the S3 bucket named folder exists.
func (fs *S3Fs) FolderExists(ctx context.Context, folder string) (bool, error) {
	found, err := fs.s3.BucketExists(ctx, folder)
	if err != nil {
		return false, fmt.Errorf("cannot check for folder %v: %w", folder, err)
	}
	return found, nil
}

// FolderCreate creates a new S3 bucket named folder with the provided options.
func (fs *S3Fs) FolderCreate(ctx context.Context, folder string, opts FolderCreateOptions) error {
	if err := fs.s3.MakeBucket(ctx, folder, minio.MakeBucketOptions{ObjectLocking: opts.ObjectLocking}); err != nil {
		return fmt.Errorf("cannot create bucket %s: %w", folder, err)
	}
	return nil
}

// FileGet downloads and returns the full contents of the object folder/name.
// It returns a *NotFoundError if the object does not exist (HTTP 404).
func (fs *S3Fs) FileGet(ctx context.Context, folder, name string, opts FileGetOptions) ([]byte, error) {
	object, err := fs.s3.GetObject(ctx, folder, name, minio.GetObjectOptions{VersionID: opts.VersionID})
	if err != nil {
		// no file no error
		var s3Err minio.ErrorResponse
		if errors.As(err, &s3Err) && s3Err.StatusCode == http.StatusNotFound {
			return nil, &NotFoundError{err: s3Err}
		}
		return nil, fmt.Errorf("cannot get file info for %v/%v: %w", folder, name, err)
	}
	defer object.Close()

	var b = &bytes.Buffer{}
	if _, err := io.Copy(b, object); err != nil {
		return nil, fmt.Errorf("cannot copy data from %v/%v: %w", folder, name, err)
	}
	return b.Bytes(), nil
}

// FilePut uploads data as object name inside bucket folder.
func (fs *S3Fs) FilePut(ctx context.Context, folder, name string, data []byte, opts FilePutOptions) error {
	if _, err := fs.s3.PutObject(
		ctx,
		folder,
		name,
		bytes.NewReader(data),
		int64(len(data)),
		minio.PutObjectOptions{ContentType: opts.ContentType, Progress: opts.Progress},
	); err != nil {
		return fmt.Errorf("cannot put %v/%v: %w", folder, name, err)
	}
	return nil
}

// FileWrite streams size bytes from r into object name inside bucket folder.
func (fs *S3Fs) FileWrite(ctx context.Context, folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	if _, err := fs.s3.PutObject(
		ctx,
		folder,
		name,
		r,
		size,
		minio.PutObjectOptions{ContentType: opts.ContentType, Progress: opts.Progress},
	); err != nil {
		return fmt.Errorf("cannot put %v/%v: %w", folder, name, err)
	}
	return nil
}

// FileRead streams size bytes (or until EOF when size is -1) from object
// folder/name to w.
func (fs *S3Fs) FileRead(ctx context.Context, folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	object, err := fs.s3.GetObject(
		ctx,
		folder,
		name,
		minio.GetObjectOptions{},
	)
	if err != nil {
		return fmt.Errorf("cannot get object %v/%v: %w", folder, name, err)
	}
	defer object.Close()
	if size == -1 {
		if _, err := io.Copy(w, object); err != nil {
			return fmt.Errorf("cannot read from object %v/%v: %w", folder, name, err)
		}
	} else {
		if _, err := io.CopyN(w, object, size); err != nil {
			if err != io.ErrUnexpectedEOF && err != io.EOF {
				return fmt.Errorf("cannot read from object %v/%v: %w", folder, name, err)
			}
		}
	}
	return nil
}

// FileOpenRead opens object folder/name for streaming reads. The caller must
// close the returned io.ReadCloser.
func (fs *S3Fs) FileOpenRead(ctx context.Context, folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	object, err := fs.s3.GetObject(
		ctx,
		folder,
		name,
		minio.GetObjectOptions{},
	)
	if err != nil {
		return nil, fmt.Errorf("cannot get object %v/%v: %w", folder, name, err)
	}
	return object, nil
}
