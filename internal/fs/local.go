package fs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

type FileInfo struct {
	Mode    os.FileMode
	Name    string
	Size    int64
	ModTime time.Time
	IsDir   bool
}

type FS interface {
	Stat(path string) (*FileInfo, error)
	Read(path string) ([]byte, error)
	Write(path string, data []byte, mtime time.Time, mode os.FileMode) error
	Remove(path string) error
	ReadDir(path string) ([]*FileInfo, error)
	MkdirAll(path string) error
	Join(elem ...string) string
	Base(path string) string
	Dir(path string) string
	Rel(base, target string) (string, error)
}

type LocalFS struct{}

func NewLocalFS() *LocalFS {
	return &LocalFS{}
}

func (fs *LocalFS) Stat(path string) (*FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return &FileInfo{
		Name:    info.Name(),
		Size:    info.Size(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		Mode:    info.Mode().Perm(),
	}, nil
}

func (fs *LocalFS) Read(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (fs *LocalFS) tempPath(path string) string {
	return fs.Join(fs.Dir(path), ".filemirror."+fs.Base(path))
}

func (fs *LocalFS) writeTempAndReplace(path string, data []byte, mtime time.Time, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}
	tmpPath := fs.tempPath(path)
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, mode.Perm()); err != nil {
		return errors.Join(fmt.Errorf("failed to set permissions on %s: %w", tmpPath, err), os.Remove(tmpPath))
	}
	if err := os.Chtimes(tmpPath, mtime, mtime); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to set mtime on temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to replace %s with temp file %s: %w", path, tmpPath, err)
	}
	return nil
}

func (fs *LocalFS) Write(path string, data []byte, mtime time.Time, mode os.FileMode) error {
	if err := fs.writeTempAndReplace(path, data, mtime, mode); err != nil {
		return err
	}
	return nil
}

func (fs *LocalFS) Remove(path string) error {
	return os.Remove(path)
}

func (fs *LocalFS) ReadDir(path string) ([]*FileInfo, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	result := make([]*FileInfo, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		result = append(result, &FileInfo{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime(),
			IsDir:   e.IsDir(),
			Mode:    info.Mode().Perm(),
		})
	}
	return result, nil
}

func (fs *LocalFS) MkdirAll(path string) error {
	return os.MkdirAll(path, 0755)
}

func (fs *LocalFS) Join(elem ...string) string {
	return filepath.Join(elem...)
}

func (fs *LocalFS) Base(path string) string {
	return filepath.Base(path)
}

func (fs *LocalFS) Dir(path string) string {
	return filepath.Dir(path)
}

func (fs *LocalFS) Rel(base, target string) (string, error) {
	return filepath.Rel(base, target)
}

func (fs *LocalFS) CopyTo(w io.Writer, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func (fs *LocalFS) CopyFrom(r io.Reader, path string, mtime time.Time, mode os.FileMode) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := fs.writeTempAndReplace(path, data, mtime, mode); err != nil {
		return err
	}
	return nil
}

func (fs *LocalFS) Close() error {
	return nil
}

type ReadWriter interface {
	FS
	CopyTo(w io.Writer, path string) error
	CopyFrom(r io.Reader, path string, mtime time.Time, mode os.FileMode) error
	Close() error
}
