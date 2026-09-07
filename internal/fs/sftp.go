package fs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpFile interface {
	io.Reader
	io.Writer
	io.Closer
}

type sftpClient interface {
	Stat(path string) (os.FileInfo, error)
	Open(path string) (sftpFile, error)
	Create(path string) (sftpFile, error)
	Chmod(path string, mode os.FileMode) error
	Chtimes(path string, atime, mtime time.Time) error
	RemoveDirectory(path string) error
	Remove(path string) error
	ReadDir(path string) ([]os.FileInfo, error)
	MkdirAll(path string) error
	PosixRename(oldname, newname string) error
	Close() error
}

type SFTPFS struct {
	client sftpClient
}

type sftpClientAdapter struct {
	client *sftp.Client
}

func (a *sftpClientAdapter) Stat(path string) (os.FileInfo, error) {
	return a.client.Stat(path)
}

func (a *sftpClientAdapter) Open(path string) (sftpFile, error) {
	return a.client.Open(path)
}

func (a *sftpClientAdapter) Create(path string) (sftpFile, error) {
	return a.client.Create(path)
}

func (a *sftpClientAdapter) Chmod(path string, mode os.FileMode) error {
	return a.client.Chmod(path, mode)
}

func (a *sftpClientAdapter) Chtimes(path string, atime, mtime time.Time) error {
	return a.client.Chtimes(path, atime, mtime)
}

func (a *sftpClientAdapter) RemoveDirectory(path string) error {
	return a.client.RemoveDirectory(path)
}

func (a *sftpClientAdapter) Remove(path string) error {
	return a.client.Remove(path)
}

func (a *sftpClientAdapter) ReadDir(path string) ([]os.FileInfo, error) {
	return a.client.ReadDir(path)
}

func (a *sftpClientAdapter) MkdirAll(path string) error {
	return a.client.MkdirAll(path)
}

func (a *sftpClientAdapter) PosixRename(oldname, newname string) error {
	return a.client.PosixRename(oldname, newname)
}

func (a *sftpClientAdapter) Close() error {
	return a.client.Close()
}

func NewSFTPFS(sshClient *ssh.Client) (*SFTPFS, error) {
	client, err := sftp.NewClient(sshClient)
	if err != nil {
		return nil, err
	}
	return &SFTPFS{client: &sftpClientAdapter{client: client}}, nil
}

func newSFTPFSWithClient(client sftpClient) *SFTPFS {
	return &SFTPFS{client: client}
}

func (fs *SFTPFS) Stat(remotePath string) (*FileInfo, error) {
	info, err := fs.client.Stat(remotePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, os.ErrNotExist
		}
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

func (fs *SFTPFS) Read(remotePath string) ([]byte, error) {
	f, err := fs.client.Open(remotePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

func (fs *SFTPFS) tempPath(remotePath string) string {
	return fs.Join(fs.Dir(remotePath), ".filemirror."+fs.Base(remotePath))
}

func (fs *SFTPFS) Write(remotePath string, data []byte, mtime time.Time, mode os.FileMode) error {
	dir := fs.Dir(remotePath)
	if err := fs.MkdirAll(dir); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	tmpPath := fs.tempPath(remotePath)

	f, err := fs.client.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create temp file %s: %w", tmpPath, err)
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}
	if err = f.Close(); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to close temp file %s: %w", tmpPath, err)
	}
	if err := fs.SetMtime(tmpPath, mtime); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to set mtime on temp file %s: %w", tmpPath, err)
	}
	if err := fs.setTempMode(tmpPath, mode); err != nil {
		return err
	}
	if err := fs.client.PosixRename(tmpPath, remotePath); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to replace %s with temp file %s: %w", remotePath, tmpPath, err)
	}
	return nil
}

func (fs *SFTPFS) SetMtime(remotePath string, mtime time.Time) error {
	return fs.client.Chtimes(remotePath, mtime, mtime)
}

func (fs *SFTPFS) Remove(remotePath string) error {
	info, err := fs.client.Stat(remotePath)
	if err != nil {
		return err
	}

	if info.IsDir() {
		return fs.client.RemoveDirectory(remotePath)
	}
	return fs.client.Remove(remotePath)
}

func (fs *SFTPFS) ReadDir(remotePath string) ([]*FileInfo, error) {
	entries, err := fs.client.ReadDir(remotePath)
	if err != nil {
		return nil, err
	}

	result := make([]*FileInfo, 0, len(entries))
	for _, entry := range entries {
		result = append(result, &FileInfo{
			Name:    entry.Name(),
			Size:    entry.Size(),
			ModTime: entry.ModTime(),
			IsDir:   entry.IsDir(),
			Mode:    entry.Mode().Perm(),
		})
	}
	return result, nil
}

func (fs *SFTPFS) MkdirAll(remotePath string) error {
	return fs.client.MkdirAll(remotePath)
}

func (fs *SFTPFS) Join(elem ...string) string {
	return path.Join(elem...)
}

func (fs *SFTPFS) Base(remotePath string) string {
	return path.Base(remotePath)
}

func (fs *SFTPFS) Dir(remotePath string) string {
	return path.Dir(remotePath)
}

func (fs *SFTPFS) Rel(base, target string) (string, error) {
	base = path.Base(base)
	target = path.Base(target)
	if target == base {
		return ".", nil
	}
	if len(target) > len(base) && target[:len(base)+1] == base+"/" {
		return target[len(base)+1:], nil
	}
	return "", os.ErrInvalid
}

func (fs *SFTPFS) CopyTo(w io.Writer, remotePath string) error {
	f, err := fs.client.Open(remotePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	_, err = io.Copy(w, f)
	return err
}

func (fs *SFTPFS) CopyFrom(r io.Reader, remotePath string, mtime time.Time, mode os.FileMode) error {
	dir := fs.Dir(remotePath)
	if err := fs.MkdirAll(dir); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	tmpPath := fs.tempPath(remotePath)
	f, err := fs.client.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create temp file %s: %w", tmpPath, err)
	}
	if _, err = io.Copy(f, r); err != nil {
		_ = f.Close()
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}
	if err = f.Close(); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to close temp file %s: %w", tmpPath, err)
	}
	if err := fs.SetMtime(tmpPath, mtime); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to set mtime on temp file %s: %w", tmpPath, err)
	}
	if err := fs.setTempMode(tmpPath, mode); err != nil {
		return err
	}
	if err := fs.client.PosixRename(tmpPath, remotePath); err != nil {
		_ = fs.client.Remove(tmpPath)
		return fmt.Errorf("failed to replace %s with temp file %s: %w", remotePath, tmpPath, err)
	}
	return nil
}

func (fs *SFTPFS) Close() error {
	return fs.client.Close()
}

var _ io.Closer = (*SFTPFS)(nil)

func (fs *SFTPFS) setTempMode(tmpPath string, mode os.FileMode) error {
	if err := fs.client.Chmod(tmpPath, mode.Perm()); err != nil {
		return errors.Join(fmt.Errorf("failed to set permissions on %s: %w", tmpPath, err), fs.client.Remove(tmpPath))
	}
	return nil
}
