package filesystem

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/je4/utils/v2/pkg/zLogger"
)

// LocalFs implements FileSystem backed by a directory on the local OS filesystem.
type LocalFs struct {
	basepath string
	logger   zLogger.ZLogger
}

var _ FileSystem = (*LocalFs)(nil)

// FileExists reports whether filename exists and is a regular file (not a directory).
func FileExists(filename string) bool {
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return false
	}
	return !info.IsDir()
}

// FolderExists reports whether filename exists and is a directory.
func FolderExists(filename string) bool {
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return false
	}
	return info.IsDir()
}

// NewLocalFs returns a LocalFs rooted at basepath. It fails if basepath does
// not already exist as a directory.
func NewLocalFs(basepath string, logger zLogger.ZLogger) (*LocalFs, error) {
	if !FolderExists(basepath) {
		return nil, fmt.Errorf("path %v does not exists", basepath)
	}
	return &LocalFs{basepath: basepath, logger: logger}, nil
}

// Protocol returns "file://".
func (fs *LocalFs) Protocol() string {
	return "file://"
}

// String returns the configured base directory path.
func (fs *LocalFs) String() string {
	return fs.basepath
}

// FileStat returns os.FileInfo for basepath/folder/name.
func (fs *LocalFs) FileStat(_ context.Context, folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	path := filepath.Join(folder, name)
	return os.Stat(filepath.Join(fs.basepath, path))
}

// FileExists reports whether basepath/folder/name exists as a file.
func (fs *LocalFs) FileExists(_ context.Context, folder, name string) (bool, error) {
	path := filepath.Join(folder, name)
	return FileExists(filepath.Join(fs.basepath, path)), nil
}

// FolderExists reports whether basepath/folder exists as a directory.
func (fs *LocalFs) FolderExists(_ context.Context, folder string) (bool, error) {
	return FolderExists(filepath.Join(fs.basepath, folder)), nil
}

// FolderCreate creates basepath/folder (and any missing parent directories) if
// it does not already exist.
func (fs *LocalFs) FolderCreate(_ context.Context, folder string, opts FolderCreateOptions) error {
	path := filepath.Join(fs.basepath, folder)
	if FolderExists(path) {
		return nil
	}
	if fs.logger != nil {
		fs.logger.Debug().Msgf("create folder %v", path)
	}
	err := os.MkdirAll(path, 0755)
	if err != nil {
		return fmt.Errorf("cannot create folder %v: %w", path, err)
	}
	return nil
}

// FileGet reads and returns the entire contents of basepath/folder/name.
func (fs *LocalFs) FileGet(_ context.Context, folder, name string, opts FileGetOptions) ([]byte, error) {
	path := filepath.Join(folder, name)
	data, err := os.ReadFile(filepath.Join(fs.basepath, path))
	if err != nil {
		return nil, fmt.Errorf("cannot read file %v: %w", path, err)
	}
	return data, nil
}

// FilePut writes data to basepath/folder/name, creating the target folder if
// it does not exist.
func (fs *LocalFs) FilePut(ctx context.Context, folder, name string, data []byte, opts FilePutOptions) error {
	if err := fs.FolderCreate(ctx, folder, FolderCreateOptions{}); err != nil {
		return fmt.Errorf("cannot create folder %v: %w", folder, err)
	}
	path := filepath.Join(fs.basepath, filepath.Join(folder, name))
	if fs.logger != nil {
		fs.logger.Debug().Msgf("writing data to: %v", path)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("cannot write data to %v: %w", path, err)
	}
	return nil
}

// FileWrite streams size bytes from r (or until EOF when size is -1) into
// basepath/folder/name, truncating any existing file.
func (fs *LocalFs) FileWrite(ctx context.Context, folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	if err := fs.FolderCreate(ctx, folder, FolderCreateOptions{}); err != nil {
		return fmt.Errorf("cannot create folder %v: %w", folder, err)
	}
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("cannot open file %v: %w", path, err)
	}
	defer file.Close()
	if size == -1 {
		if _, err := io.Copy(file, r); err != nil {
			return fmt.Errorf("cannot write to file %v: %w", path, err)
		}
	} else {
		if _, err := io.CopyN(file, r, size); err != nil {
			if err != io.EOF && err != io.ErrUnexpectedEOF {
				return fmt.Errorf("cannot write to file %v: %w", path, err)
			}
		}
	}
	return nil
}

// FileRead streams size bytes (or until EOF when size is -1) from
// basepath/folder/name to w.
func (fs *LocalFs) FileRead(_ context.Context, folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_RDONLY, 0644)
	if err != nil {
		return fmt.Errorf("cannot open file %v: %w", path, err)
	}
	defer file.Close()
	if size == -1 {
		if _, err := io.Copy(w, file); err != nil {
			return fmt.Errorf("cannot read from %v/%v: %w", path, name, err)
		}
	} else {
		if _, err := io.CopyN(w, file, size); err != nil {
			return fmt.Errorf("cannot read from %v/%v: %w", path, name, err)
		}
	}
	return nil
}

// FileOpenRead opens basepath/folder/name read-only and returns the file handle.
// Callers must close the returned io.ReadCloser.
func (fs *LocalFs) FileOpenRead(_ context.Context, folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_RDONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("cannot open file %v: %w", path, err)
	}
	return file, nil
}
