package fs

import (
	"fmt"
	"io"
	"os"
	"path"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type SFTPFS struct {
	client *sftp.Client
}

func NewSFTPFS(sshClient *ssh.Client) (*SFTPFS, error) {
	client, err := sftp.NewClient(sshClient)
	if err != nil {
		return nil, err
	}
	return &SFTPFS{client: client}, nil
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

func (fs *SFTPFS) Write(remotePath string, data []byte, mtime time.Time) error {
	f, err := fs.client.Create(remotePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	_, err = f.Write(data)
	if err != nil {
		return err
	}

	return fs.SetMtime(remotePath, mtime)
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

func (fs *SFTPFS) CopyFrom(r io.Reader, remotePath string, mtime time.Time) error {
	dir := fs.Dir(remotePath)
	if err := fs.MkdirAll(dir); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	f, err := fs.client.Create(remotePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	_, err = io.Copy(f, r)
	if err != nil {
		return err
	}

	return fs.SetMtime(remotePath, mtime)
}

func (fs *SFTPFS) Close() error {
	return fs.client.Close()
}

var _ io.Closer = (*SFTPFS)(nil)
