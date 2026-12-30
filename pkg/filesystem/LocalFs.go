package filesystem

import (
	"emperror.dev/errors"
	"fmt"
	"github.com/op/go-logging"
	"io"
	"os"
	"path/filepath"
)

// LocalFs implements FileSystem backed by a directory on the local OS filesystem.
type LocalFs struct {
	basepath string
	logger   *logging.Logger
}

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
func NewLocalFs(basepath string, logger *logging.Logger) (*LocalFs, error) {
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
func (fs *LocalFs) FileStat(folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	path := filepath.Join(folder, name)
	return os.Stat(filepath.Join(fs.basepath, path))
}

// FileExists reports whether basepath/folder/name exists as a file.
func (fs *LocalFs) FileExists(folder, name string) (bool, error) {
	path := filepath.Join(folder, name)
	return FileExists(filepath.Join(fs.basepath, path)), nil
}

// FolderExists reports whether basepath/folder exists as a directory.
func (fs *LocalFs) FolderExists(folder string) (bool, error) {
	return FolderExists(filepath.Join(fs.basepath, folder)), nil
}

// FolderCreate creates basepath/folder (and any missing parent directories) if
// it does not already exist.
func (fs *LocalFs) FolderCreate(folder string, opts FolderCreateOptions) error {
	path := filepath.Join(fs.basepath, folder)
	if FolderExists(path) {
		return nil
	}
	fs.logger.Debugf("create folder %v", path)
	err := os.MkdirAll(path, 0755)
	if err != nil {
		return errors.Wrapf(err, "cannot create folder %v", path)
	}
	return nil
}

// FileGet reads and returns the entire contents of basepath/folder/name.
func (fs *LocalFs) FileGet(folder, name string, opts FileGetOptions) ([]byte, error) {
	path := filepath.Join(folder, name)
	data, err := os.ReadFile(filepath.Join(fs.basepath, path))
	if err != nil {
		return nil, errors.Wrapf(err, "cannot read file %v", path)
	}
	return data, nil
}

// FilePut writes data to basepath/folder/name, creating the target folder if
// it does not exist.
func (fs *LocalFs) FilePut(folder, name string, data []byte, opts FilePutOptions) error {
	if err := fs.FolderCreate(folder, FolderCreateOptions{}); err != nil {
		return errors.Wrapf(err, "cannot create folder %v", folder)
	}
	path := filepath.Join(fs.basepath, filepath.Join(folder, name))
	fs.logger.Debugf("writing data to: %v", path)
	if err := os.WriteFile(path, data, 0644); err != nil {
		return errors.Wrapf(err, "cannot write data to %v", path)
	}
	return nil
}

// FileWrite streams size bytes from r (or until EOF when size is -1) into
// basepath/folder/name, truncating any existing file.
func (fs *LocalFs) FileWrite(folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	if err := fs.FolderCreate(folder, FolderCreateOptions{}); err != nil {
		return errors.Wrapf(err, "cannot create folder %v", folder)
	}
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return errors.Wrapf(err, "cannot open file %v", path)
	}
	defer file.Close()
	if size == -1 {
		if _, err := io.Copy(file, r); err != nil {
			return errors.Wrapf(err, "cannot write to file %v", path)
		}
	} else {
		if _, err := io.CopyN(file, r, size); err != nil {
			if err != io.EOF && err != io.ErrUnexpectedEOF {
				return errors.Wrapf(err, "cannot write to file %v", path)
			}
		}
	}
	return nil
}

// FileRead streams size bytes (or until EOF when size is -1) from
// basepath/folder/name to w.
func (fs *LocalFs) FileRead(folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_RDONLY, 0644)
	if err != nil {
		return errors.Wrapf(err, "cannot open file %v", path)
	}
	defer file.Close()
	if size == -1 {
		if _, err := io.Copy(w, file); err != nil {
			return errors.Wrapf(err, "cannot read from %v/%v", path, name)
		}
	} else {
		if _, err := io.CopyN(w, file, size); err != nil {
			return errors.Wrapf(err, "cannot read from %v/%v", path, name)
		}
	}
	return nil
}

// FileOpenRead opens basepath/folder/name read-only and returns the file handle.
// Callers must close the returned io.ReadCloser.
func (fs *LocalFs) FileOpenRead(folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	path := filepath.Join(folder, name)
	file, err := os.OpenFile(filepath.Join(fs.basepath, path), os.O_RDONLY, 0644)
	if err != nil {
		return nil, errors.Wrapf(err, "cannot open file %v", path)
	}
	return file, nil
}
