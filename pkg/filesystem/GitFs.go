package filesystem

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/je4/utils/v2/pkg/zLogger"
)

// GitFs wraps a LocalFs rooted at a Git repository and automatically stages
// newly created files in the Git worktree. Call Commit to record staged changes.
type GitFs struct {
	localFs *LocalFs
	repo    *git.Repository
	logger  zLogger.ZLogger
}

var _ FileSystem = (*GitFs)(nil)

// NewGitFs opens an existing Git repository at basepath backed by LocalFs.
func NewGitFs(basepath string, logger zLogger.ZLogger) (*GitFs, error) {
	if !FolderExists(basepath) {
		return nil, fmt.Errorf("path %v does not exists", basepath)
	}
	localfs, err := NewLocalFs(basepath, logger)
	if err != nil {
		return nil, fmt.Errorf("cannot create local fs: %w", err)
	}
	gitFs := &GitFs{
		localFs: localfs,
		logger:  logger,
	}
	if err := gitFs.Open(); err != nil {
		return nil, fmt.Errorf("cannot open gitfs: %w", err)
	}

	return gitFs, nil
}

// Protocol returns "git://".
func (fs *GitFs) Protocol() string {
	return "git://"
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
		return fmt.Errorf("cannot open git repository at %v: %w", fs.localFs.basepath, err)
	}
	return nil
}

// FileStat delegates metadata lookup to the underlying LocalFs.
func (fs *GitFs) FileStat(ctx context.Context, folder, name string, opts FileStatOptions) (os.FileInfo, error) {
	return fs.localFs.FileStat(ctx, folder, name, opts)
}

// FileExists delegates existence checks to the underlying LocalFs.
func (fs *GitFs) FileExists(ctx context.Context, folder, name string) (bool, error) {
	return fs.localFs.FileExists(ctx, folder, name)
}

// FolderExists delegates folder existence checks to the underlying LocalFs.
func (fs *GitFs) FolderExists(ctx context.Context, folder string) (bool, error) {
	return fs.localFs.FolderExists(ctx, folder)
}

// FolderCreate delegates folder creation to the underlying LocalFs.
func (fs *GitFs) FolderCreate(ctx context.Context, folder string, opts FolderCreateOptions) error {
	return fs.localFs.FolderCreate(ctx, folder, opts)
}

// FileGet delegates file reads to the underlying LocalFs.
func (fs *GitFs) FileGet(ctx context.Context, folder, name string, opts FileGetOptions) ([]byte, error) {
	return fs.localFs.FileGet(ctx, folder, name, opts)
}

// FilePut writes data via LocalFs and stages the file in the Git worktree if it
// is newly created.
func (fs *GitFs) FilePut(ctx context.Context, folder, name string, data []byte, opts FilePutOptions) error {
	isUpdate, err := fs.FileExists(ctx, folder, name)
	if err != nil {
		return fmt.Errorf("cannot stat file %v/%v: %w", folder, name, err)
	}
	if err := fs.localFs.FilePut(ctx, folder, name, data, opts); err != nil {
		return err
	}
	if !isUpdate {
		w, err := fs.repo.Worktree()
		if err != nil {
			return fmt.Errorf("cannot open worktree of %v: %w", fs.localFs.basepath, err)
		}
		if _, err := w.Add(filepath.Join(folder, name)); err != nil {
			return fmt.Errorf("cannot add %v/%v/%v to repository: %w", fs.localFs.basepath, folder, name, err)
		}
	}
	return nil
}

// FileWrite streams content via LocalFs and stages the file in the Git worktree
// if it is newly created.
func (fs *GitFs) FileWrite(ctx context.Context, folder, name string, r io.Reader, size int64, opts FilePutOptions) error {
	isUpdate, err := fs.FileExists(ctx, folder, name)
	if err != nil {
		return fmt.Errorf("cannot stat file %v/%v: %w", folder, name, err)
	}
	if err := fs.localFs.FileWrite(ctx, folder, name, r, size, opts); err != nil {
		return err
	}
	if !isUpdate {
		w, err := fs.repo.Worktree()
		if err != nil {
			return fmt.Errorf("cannot open worktree of %v: %w", fs.localFs.basepath, err)
		}
		fname := filepath.Join(folder, name)
		if fs.logger != nil {
			fs.logger.Debug().Msgf("adding %v to git", fname)
		}
		if _, err := w.Add(fname); err != nil {
			return fmt.Errorf("cannot add %v/%v/%v to repository: %w", fs.localFs.basepath, folder, name, err)
		}
	}

	return nil
}

// FileRead delegates streaming reads to the underlying LocalFs.
func (fs *GitFs) FileRead(ctx context.Context, folder, name string, w io.Writer, size int64, opts FileGetOptions) error {
	return fs.localFs.FileRead(ctx, folder, name, w, size, opts)
}

// FileOpenRead delegates opening a read handle to the underlying LocalFs.
func (fs *GitFs) FileOpenRead(ctx context.Context, folder, name string, opts FileGetOptions) (io.ReadCloser, error) {
	return fs.localFs.FileOpenRead(ctx, folder, name, opts)
}

// Commit commits all staged changes in the Git worktree using the provided
// commit message and author name/email.
func (fs *GitFs) Commit(msg, name, email string) error {
	w, err := fs.repo.Worktree()
	if err != nil {
		return fmt.Errorf("cannot get worktree: %w", err)
	}
	commit, err := w.Commit(msg, &git.CommitOptions{
		Author: &object.Signature{
			Name:  name,
			Email: email,
			When:  time.Now()},
	})
	if err != nil {
		return fmt.Errorf("cannot commit: %w", err)
	}
	obj, err := fs.repo.CommitObject(commit)
	if err != nil {
		return fmt.Errorf("cannot commit: %w", err)
	}
	fmt.Println(obj)
	return nil
}
