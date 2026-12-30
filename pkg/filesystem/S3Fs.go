package filesystem

import (
	"bytes"
	"context"
	"emperror.dev/errors"
	"fmt"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"io"
	"net/http"
	"os"
)

// S3Fs implements FileSystem backed by an S3-compatible object store (such as
// MinIO). Folders map to S3 buckets and file names map to object keys.
type S3Fs struct {
	s3       *minio.Client
	endpoint string
}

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
		return nil, errors.Wrap(err, "cannot conntct to s3 instance")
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
func (fs *S3Fs) FileStat(folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	sinfo, err := fs.s3.StatObject(context.Background(), folder, name, minio.StatObjectOptions{})
	if err != nil {
		// no file no error
		s3Err, ok := err.(minio.ErrorResponse)
		if ok {
			if s3Err.StatusCode == http.StatusNotFound {
				return nil, &NotFoundError{err: err}
			}
		}
		return nil, errors.Wrapf(err, "cannot get file info for %v/%v", folder, name)
	}
	return NewS3FileInfo(folder, name, sinfo), nil
}

// FileExists reports whether the object name exists inside bucket folder.
func (fs *S3Fs) FileExists(folder, name string) (bool, error) {
	_, err := fs.FileStat(folder, name, FileStatOptions{})
	if err != nil {
		// no file no error
		if IsNotFoundError(err) {
			return false, nil
		}
		return false, errors.Wrapf(err, "cannot get file info for %v/%v", folder, name)
	}
	return true, nil
}

// FolderExists reports whether the S3 bucket named folder exists.
func (fs *S3Fs) FolderExists(folder string) (bool, error) {
	found, err := fs.s3.BucketExists(context.Background(), folder)
	if err != nil {
		return false, errors.Wrapf(err, "cannot get check for folder %v", folder)
	}
	return found, nil
}

// FolderCreate creates a new S3 bucket named folder with the provided options.
func (fs *S3Fs) FolderCreate(folder string, opts FolderCreateOptions) error {
	if err := fs.s3.MakeBucket(context.Background(), folder, minio.MakeBucketOptions{ObjectLocking: opts.ObjectLocking}); err != nil {
		return errors.Wrapf(err, "cannot create bucket %s", folder)
	}
	return nil
}

// FileGet downloads and returns the full contents of the object folder/name.
// It returns a *NotFoundError if the object does not exist (HTTP 404).
func (fs *S3Fs) FileGet(folder, name string, opts FileGetOptions) ([]byte, error) {
	object, err := fs.s3.GetObject(context.Background(), folder, name, minio.GetObjectOptions{VersionID: opts.VersionID})
	if err != nil {
		// no file no error
		s3Err, ok := err.(minio.ErrorResponse)
		if ok {
			if s3Err.StatusCode == http.StatusNotFound {
				return nil, &NotFoundError{err: s3Err}
			}
		}
		return nil, errors.Wrapf(err, "cannot get file info for %v/%v", folder, name)
	}

	var b = &bytes.Buffer{}
	if _, err := io.Copy(b, object); err != nil {
		return nil, errors.Wrapf(err, "cannot copy data from %v/%v", folder, name)
	}
	return b.Bytes(), nil
}

// FilePut uploads data as object name inside bucket folder.
func (fs *S3Fs) FilePut(folder, name string, data []byte, opts FilePutOptions) error {
	if _, err := fs.s3.PutObject(
		context.Background(),
		folder,
		name,
		bytes.NewReader(data),
		int64(len(data)),
		minio.PutObjectOptions{ContentType: opts.ContentType, Progress: opts.Progress},
	); err != nil {
		return errors.Wrapf(err, "cannot put %v/%v", folder, name)
	}
	return nil
}

// FileWrite streams size bytes from r into object name inside bucket folder.
func (fs *S3Fs) FileWrite(folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	if _, err := fs.s3.PutObject(
		context.Background(),
		folder,
		name,
		r,
		size,
		minio.PutObjectOptions{ContentType: opts.ContentType, Progress: opts.Progress},
	); err != nil {
		return errors.Wrapf(err, "cannot put %v/%v", folder, name)
	}
	return nil
}

// FileRead streams size bytes (or until EOF when size is -1) from object
// folder/name to w.
func (fs *S3Fs) FileRead(folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	object, err := fs.s3.GetObject(
		context.Background(),
		folder,
		name,
		minio.GetObjectOptions{},
	)
	if err != nil {
		return errors.Wrapf(err, "cannot get object %v/%v", folder, name)
	}
	defer object.Close()
	if size == -1 {
		if _, err := io.Copy(w, object); err != nil {
			return errors.Wrapf(err, "cannot read from obect %v/%v", folder, name)
		}
	} else {
		if _, err := io.CopyN(w, object, size); err != nil {
			if err != io.ErrUnexpectedEOF && err != io.EOF {
				return errors.Wrapf(err, "cannot read from obect %v/%v", folder, name)
			}
		}
	}
	return nil
}

// FileOpenRead opens object folder/name for streaming reads. The caller must
// close the returned io.ReadCloser.
func (fs *S3Fs) FileOpenRead(folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	object, err := fs.s3.GetObject(
		context.Background(),
		folder,
		name,
		minio.GetObjectOptions{},
	)
	if err != nil {
		return nil, errors.Wrapf(err, "cannot get object %v/%v", folder, name)
	}
	return object, nil
}
