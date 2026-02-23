package fs

import (
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type RemoteFS struct {
	Client  *ssh.Client
	Session *ssh.Session
}

func NewRemoteFS(client *ssh.Client) (*RemoteFS, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	return &RemoteFS{
		Client:  client,
		Session: session,
	}, nil
}

func (fs *RemoteFS) Stat(remotePath string) (*FileInfo, error) {
	cmd := fmt.Sprintf("stat --printf='%%n %%s %%Y\\n' %q 2>/dev/null || stat -f='%%n %%s %%m' %q 2>/dev/null || ls -la %q", remotePath, remotePath, remotePath)
	out, err := fs.Session.CombinedOutput(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to stat %s: %w", remotePath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return nil, os.ErrNotExist
	}
	parts := strings.Fields(lines[0])
	if len(parts) < 3 {
		info, err := fs.lsStat(remotePath)
		if err != nil {
			return nil, err
		}
		return info, nil
	}

	isDir := len(parts) > 3 && parts[0][0] == 'd'

	mtime, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		mtime = 0
	}

	size, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		size = 0
	}

	return &FileInfo{
		Name:    path.Base(remotePath),
		Size:    size,
		ModTime: time.Unix(mtime, 0),
		IsDir:   isDir,
	}, nil
}

func (fs *RemoteFS) lsStat(remotePath string) (*FileInfo, error) {
	cmd := fmt.Sprintf("ls -la --time-style=+%s %q", "%Y", remotePath)
	out, err := fs.Session.CombinedOutput(cmd)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return nil, os.ErrNotExist
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 6 {
		return nil, fmt.Errorf("unexpected ls output: %s", lines[0])
	}

	mtime, err := strconv.ParseInt(fields[5], 10, 64)
	if err != nil {
		return nil, err
	}

	size, err := strconv.ParseInt(fields[4], 10, 64)
	if err != nil {
		return nil, err
	}

	isDir := fields[0][0] == 'd'

	return &FileInfo{
		Name:    fields[6],
		Size:    size,
		ModTime: time.Unix(mtime, 0),
		IsDir:   isDir,
	}, nil
}

func (fs *RemoteFS) Read(remotePath string) ([]byte, error) {
	cmd := fmt.Sprintf("cat %q", remotePath)
	out, err := fs.Session.Output(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", remotePath, err)
	}
	return out, nil
}

func (fs *RemoteFS) Write(remotePath string, data []byte, mtime time.Time) error {
	stdin, err := fs.Session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to open stdin for %s: %w", remotePath, err)
	}
	_, err = stdin.Write(data)
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("failed to write to %s: %w", remotePath, err)
	}
	_ = stdin.Close()
	if err := fs.Session.Wait(); err != nil {
		return fmt.Errorf("failed to write %s: %w", remotePath, err)
	}

	if err := fs.SetMtime(remotePath, mtime); err != nil {
		return fmt.Errorf("failed to set mtime on %s: %w", remotePath, err)
	}

	return nil
}

func (fs *RemoteFS) SetMtime(remotePath string, mtime time.Time) error {
	ts := mtime.Format("200601021504.05")
	cmd := fmt.Sprintf("touch -t %s %q", ts, remotePath)
	if err := fs.Session.Run(cmd); err != nil {
		return fmt.Errorf("failed to set mtime on %s: %w", remotePath, err)
	}
	return nil
}

func (fs *RemoteFS) Remove(remotePath string) error {
	cmd := fmt.Sprintf("rm -f %q", remotePath)
	if err := fs.Session.Run(cmd); err != nil {
		return fmt.Errorf("failed to remove %s: %w", remotePath, err)
	}
	return nil
}

func (fs *RemoteFS) ReadDir(remotePath string) ([]*FileInfo, error) {
	cmd := fmt.Sprintf("ls -la --time-style=+%s %q", "%Y", remotePath)
	out, err := fs.Session.CombinedOutput(cmd)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return nil, nil
	}

	result := make([]*FileInfo, 0, len(lines)-1)
	for i, line := range lines {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		isDir := fields[0][0] == 'd'
		if isDir && fields[7] == "." || fields[7] == ".." {
			continue
		}

		size, _ := strconv.ParseInt(fields[4], 10, 64)
		mtime, _ := strconv.ParseInt(fields[5], 10, 64)

		result = append(result, &FileInfo{
			Name:    fields[7],
			Size:    size,
			ModTime: time.Unix(mtime, 0),
			IsDir:   isDir,
		})
	}
	return result, nil
}

func (fs *RemoteFS) MkdirAll(remotePath string) error {
	cmd := fmt.Sprintf("mkdir -p %q", remotePath)
	if err := fs.Session.Run(cmd); err != nil {
		return fmt.Errorf("failed to mkdir %s: %w", remotePath, err)
	}
	return nil
}

func (fs *RemoteFS) Join(elem ...string) string {
	return path.Join(elem...)
}

func (fs *RemoteFS) Base(remotePath string) string {
	return path.Base(remotePath)
}

func (fs *RemoteFS) Dir(remotePath string) string {
	return path.Dir(remotePath)
}

func (fs *RemoteFS) Rel(base, target string) (string, error) {
	base = strings.TrimSuffix(base, "/")
	target = strings.TrimSuffix(target, "/")
	if strings.HasPrefix(target, base) {
		rel := strings.TrimPrefix(target, base)
		if len(rel) > 0 && rel[0] == '/' {
			return rel[1:], nil
		}
		if rel == "" {
			return ".", nil
		}
	}
	return "", fmt.Errorf("paths are not relative: %s, %s", base, target)
}

func (fs *RemoteFS) CopyTo(w io.Writer, remotePath string) error {
	cmd := fmt.Sprintf("cat %q", remotePath)
	out, err := fs.Session.Output(cmd)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", remotePath, err)
	}
	_, err = w.Write(out)
	return err
}

func (fs *RemoteFS) CopyFrom(r io.Reader, remotePath string, mtime time.Time) error {
	stdin, err := fs.Session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to open stdin for %s: %w", remotePath, err)
	}
	_, err = io.Copy(stdin, r)
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("failed to write to %s: %w", remotePath, err)
	}
	_ = stdin.Close()
	if err := fs.Session.Wait(); err != nil {
		return fmt.Errorf("failed to write %s: %w", remotePath, err)
	}

	if err := fs.SetMtime(remotePath, mtime); err != nil {
		return fmt.Errorf("failed to set mtime on %s: %w", remotePath, err)
	}

	return nil
}

func (fs *RemoteFS) Close() error {
	if fs.Session != nil {
		_ = fs.Session.Close()
	}
	if fs.Client != nil {
		return fs.Client.Close()
	}
	return nil
}
