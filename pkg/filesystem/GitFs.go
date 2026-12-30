package filesystem

import (
	"emperror.dev/errors"
	"fmt"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/op/go-logging"
	"io"
	"os"
	"path/filepath"
	"time"
)

// GitFs wraps a LocalFs rooted at a Git repository and automatically stages
// newly created files in the Git worktree. Call Commit to record staged changes.
//
// Note: GitFs does not implement Protocol(), so it does not satisfy the full
// FileSystem interface directly unless Protocol is added.
type GitFs struct {
	localFs *LocalFs
	repo    *git.Repository
	logger  *logging.Logger
}

// NewGitFs opens an existing Git repository at basepath backed by LocalFs.
func NewGitFs(basepath string, logger *logging.Logger) (*GitFs, error) {
	if !FolderExists(basepath) {
		return nil, fmt.Errorf("path %v does not exists", basepath)
	}
	localfs, err := NewLocalFs(basepath, logger)
	if err != nil {
		return nil, errors.Wrap(err, "cannot create local fs")
	}
	gitFs := &GitFs{
		localFs: localfs,
		logger:  logger,
	}
	if err := gitFs.Open(); err != nil {
		return nil, errors.Wrap(err, "cannot open gitfs")
	}

	return gitFs, nil
}

// String returns the repository's base directory path.
func (fs *GitFs) String() string {
	return fs.localFs.basepath
}

// Open opens the underlying go-git repository at the configured base path.
func (fs *GitFs) Open() error {
	var err error
	fs.repo, err = git.PlainOpen(fs.localFs.basepath)
	if err != nil {
		return errors.Wrapf(err, "cannot open git repository at %v", fs.localFs.basepath)
	}
	return nil
}

// FileStat delegates metadata lookup to the underlying LocalFs.
func (fs *GitFs) FileStat(folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	return fs.localFs.FileStat(folder, name, opts)
}

// FileExists delegates existence checks to the underlying LocalFs.
func (fs *GitFs) FileExists(folder, name string) (bool, error) {
	return fs.localFs.FileExists(folder, name)
}

// FolderExists delegates folder existence checks to the underlying LocalFs.
func (fs *GitFs) FolderExists(folder string) (bool, error) {
	return fs.localFs.FolderExists(folder)
}

// FolderCreate delegates folder creation to the underlying LocalFs.
func (fs *GitFs) FolderCreate(folder string, opts FolderCreateOptions) error {
	return fs.localFs.FolderCreate(folder, opts)
}

// FileGet delegates file reads to the underlying LocalFs.
func (fs *GitFs) FileGet(folder, name string, opts FileGetOptions) ([]byte, error) {
	return fs.localFs.FileGet(folder, name, opts)
}

// FilePut writes data via LocalFs and stages the file in the Git worktree if it
// is newly created.
func (fs *GitFs) FilePut(folder, name string, data []byte, opts FilePutOptions) error {
	isUpdate, err := fs.FileExists(folder, name)
	if err != nil {
		return errors.Wrapf(err, "cannot stat file %v/%v", folder, name)
	}
	if err := fs.localFs.FilePut(folder, name, data, opts); err != nil {
		return err
	}
	if !isUpdate {
		w, err := fs.repo.Worktree()
		if err != nil {
			return errors.Wrapf(err, "cannot open worktree of %v", fs.localFs.basepath)
		}
		if _, err := w.Add(filepath.Join(folder, name)); err != nil {
			return errors.Wrapf(err, "cannot add %v/%v/%v to repository", fs.localFs.basepath, folder, name)
		}
	}
	return nil
}

// FileWrite streams content via LocalFs and stages the file in the Git worktree
// if it is newly created.
func (fs *GitFs) FileWrite(folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	isUpdate, err := fs.FileExists(folder, name)
	if err != nil {
		return errors.Wrapf(err, "cannot stat file %v/%v", folder, name)
	}
	if err := fs.localFs.FileWrite(folder, name, r, size, opts); err != nil {
		return err
	}
	if !isUpdate {
		w, err := fs.repo.Worktree()
		if err != nil {
			return errors.Wrapf(err, "cannot open worktree of %v", fs.localFs.basepath)
		}
		fname := filepath.Join(folder, name)
		fs.logger.Debugf("adding %v to git", fname)
		if _, err := w.Add(fname); err != nil {
			return errors.Wrapf(err, "cannot add %v/%v/%v to repository", fs.localFs.basepath, folder, name)
		}
	}

	return nil
}

// FileRead delegates streaming reads to the underlying LocalFs.
func (fs *GitFs) FileRead(folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	return fs.localFs.FileRead(folder, name, w, size, opts)
}

// FileOpenRead delegates opening a read handle to the underlying LocalFs.
func (fs *GitFs) FileOpenRead(folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	return fs.localFs.FileOpenRead(folder, name, opts)
}

// Commit commits all staged changes in the Git worktree using the provided
// commit message and author name/email.
func (fs *GitFs) Commit(msg, name, email string) error {
	w, err := fs.repo.Worktree()
	if err != nil {
		return errors.Wrap(err, "cannot get worktree")
	}
	commit, err := w.Commit(msg, &git.CommitOptions{
		Author: &object.Signature{
			Name:  name,
			Email: email,
			When:  time.Now()},
	})
	if err != nil {
		return errors.Wrap(err, "cannot commit")
	}
	obj, err := fs.repo.CommitObject(commit)
	if err != nil {
		return errors.Wrap(err, "cannot commit")
	}
	fmt.Println(obj)
	return nil
}
