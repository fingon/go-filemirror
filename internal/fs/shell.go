package fs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const invalidPermissionsFormat = "invalid permissions: %q"

type ShellFS struct {
	session Session
}

func NewShellFS(client *ssh.Client) (*ShellFS, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	return &ShellFS{
		session: &sshSession{Session: session},
	}, nil
}

func NewShellFSWithSession(session Session) *ShellFS {
	return &ShellFS{
		session: session,
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (fs *ShellFS) Stat(remotePath string) (*FileInfo, error) {
	isDir := false
	if out, err := fs.session.Output(fmt.Sprintf("test -d %s && echo isdir", shellQuote(remotePath))); err == nil {
		if strings.Contains(string(out), "isdir") {
			isDir = true
		}
	}

	cmd := fmt.Sprintf("stat --printf='%%a %%s %%Y\\n' %s 2>/dev/null || stat -f '%%Lp %%z %%m' %s 2>/dev/null || ls -la %s", shellQuote(remotePath), shellQuote(remotePath), shellQuote(remotePath))
	out, err := fs.session.CombinedOutput(cmd)
	if err != nil {
		outStr := strings.ToLower(string(out))
		if strings.Contains(outStr, "no such file") || strings.Contains(outStr, "not found") || strings.Contains(outStr, "cannot stat") {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("failed to stat %s: %w", remotePath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return nil, os.ErrNotExist
	}
	parts := strings.Fields(lines[0])
	if len(parts) != 3 {
		info, err := fs.lsStat(remotePath)
		if err != nil {
			return nil, err
		}
		return info, nil
	}

	mtime, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid modification time for %s: %w", remotePath, err)
	}

	size, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid size for %s: %w", remotePath, err)
	}

	mode, err := strconv.ParseUint(parts[0], 8, 32)
	if err != nil {
		return nil, fmt.Errorf("invalid permissions for %s: %w", remotePath, err)
	}
	return &FileInfo{
		Name:    path.Base(remotePath),
		Mode:    os.FileMode(mode).Perm(),
		Size:    size,
		ModTime: time.Unix(mtime, 0),
		IsDir:   isDir,
	}, nil
}

func (fs *ShellFS) lsStat(remotePath string) (*FileInfo, error) {
	cmd := fmt.Sprintf("ls -la --time-style=+%s %s", "%Y", shellQuote(remotePath))
	out, err := fs.session.CombinedOutput(cmd)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return nil, os.ErrNotExist
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 7 {
		if strings.HasPrefix(lines[0], "total ") {
			return nil, os.ErrNotExist
		}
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

	mode, err := parsePermissions(fields[0])
	if err != nil {
		return nil, err
	}
	isDir := fields[0][0] == 'd'

	return &FileInfo{
		Name:    fields[6],
		Mode:    mode,
		Size:    size,
		ModTime: time.Unix(mtime, 0),
		IsDir:   isDir,
	}, nil
}

func (fs *ShellFS) Read(remotePath string) ([]byte, error) {
	cmd := fmt.Sprintf("cat %s", shellQuote(remotePath))
	out, err := fs.session.Output(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", remotePath, err)
	}
	return out, nil
}

func (fs *ShellFS) tempPath(remotePath string) string {
	return fs.Join(fs.Dir(remotePath), ".filemirror."+fs.Base(remotePath))
}

func (fs *ShellFS) Write(remotePath string, data []byte, mtime time.Time, mode os.FileMode) error {
	dir := fs.Dir(remotePath)
	if err := fs.MkdirAll(dir); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	tmpPath := fs.tempPath(remotePath)
	cmd := fmt.Sprintf("cat > %s", shellQuote(tmpPath))
	stdin, err := fs.session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to open stdin for temp file %s: %w", tmpPath, err)
	}
	_, err = stdin.Write(data)
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}
	_ = stdin.Close()
	if err := fs.session.Wait(); err != nil {
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}

	_ = cmd
	if err := fs.SetMtime(tmpPath, mtime); err != nil {
		return fmt.Errorf("failed to set mtime on temp file %s: %w", tmpPath, err)
	}
	if err := fs.setTempMode(tmpPath, mode); err != nil {
		return err
	}
	replaceCmd := fmt.Sprintf("mv -f %s %s", shellQuote(tmpPath), shellQuote(remotePath))
	if err := fs.session.Run(replaceCmd); err != nil {
		return fmt.Errorf("failed to replace %s with temp file %s: %w", remotePath, tmpPath, err)
	}

	return nil
}

func (fs *ShellFS) SetMtime(remotePath string, mtime time.Time) error {
	ts := mtime.Format("200601021504.05")
	cmd := fmt.Sprintf("touch -t %s %s", ts, shellQuote(remotePath))
	if err := fs.session.Run(cmd); err != nil {
		return fmt.Errorf("failed to set mtime on %s: %w", remotePath, err)
	}
	return nil
}

func (fs *ShellFS) Remove(remotePath string) error {
	cmd := fmt.Sprintf("rm -f %s", shellQuote(remotePath))
	if err := fs.session.Run(cmd); err != nil {
		return fmt.Errorf("failed to remove %s: %w", remotePath, err)
	}
	return nil
}

func (fs *ShellFS) ReadDir(remotePath string) ([]*FileInfo, error) {
	cmd := fmt.Sprintf("ls -la --time-style=+%s %s", "%Y", shellQuote(remotePath))
	out, err := fs.session.CombinedOutput(cmd)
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
		if len(fields) < 7 {
			continue
		}
		mode, err := parsePermissions(fields[0])
		if err != nil {
			return nil, err
		}
		isDir := fields[0][0] == 'd'
		nameIdx := len(fields) - 1
		name := fields[nameIdx]
		if isDir && (name == "." || name == "..") {
			continue
		}

		size, _ := strconv.ParseInt(fields[4], 10, 64)
		mtime, _ := strconv.ParseInt(fields[5], 10, 64)

		result = append(result, &FileInfo{
			Name:    name,
			Mode:    mode,
			Size:    size,
			ModTime: time.Unix(mtime, 0),
			IsDir:   isDir,
		})
	}
	return result, nil
}

func (fs *ShellFS) MkdirAll(remotePath string) error {
	cmd := fmt.Sprintf("mkdir -p %s", shellQuote(remotePath))
	if err := fs.session.Run(cmd); err != nil {
		return fmt.Errorf("failed to mkdir %s: %w", remotePath, err)
	}
	return nil
}

func (fs *ShellFS) Join(elem ...string) string {
	return path.Join(elem...)
}

func (fs *ShellFS) Base(remotePath string) string {
	return path.Base(remotePath)
}

func (fs *ShellFS) Dir(remotePath string) string {
	return path.Dir(remotePath)
}

func (fs *ShellFS) Rel(base, target string) (string, error) {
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

func (fs *ShellFS) CopyTo(w io.Writer, remotePath string) error {
	cmd := fmt.Sprintf("cat %s", shellQuote(remotePath))
	out, err := fs.session.Output(cmd)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", remotePath, err)
	}
	_, err = w.Write(out)
	return err
}

func (fs *ShellFS) CopyFrom(r io.Reader, remotePath string, mtime time.Time, mode os.FileMode) error {
	dir := fs.Dir(remotePath)
	if err := fs.MkdirAll(dir); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	tmpPath := fs.tempPath(remotePath)
	stdin, err := fs.session.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to open stdin for temp file %s: %w", tmpPath, err)
	}
	_, err = io.Copy(stdin, r)
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}
	_ = stdin.Close()
	if err := fs.session.Wait(); err != nil {
		return fmt.Errorf("failed to write temp file %s: %w", tmpPath, err)
	}

	if err := fs.SetMtime(tmpPath, mtime); err != nil {
		return fmt.Errorf("failed to set mtime on temp file %s: %w", tmpPath, err)
	}
	if err := fs.setTempMode(tmpPath, mode); err != nil {
		return err
	}
	replaceCmd := fmt.Sprintf("mv -f %s %s", shellQuote(tmpPath), shellQuote(remotePath))
	if err := fs.session.Run(replaceCmd); err != nil {
		return fmt.Errorf("failed to replace %s with temp file %s: %w", remotePath, tmpPath, err)
	}

	return nil
}

func (fs *ShellFS) Close() error {
	if fs.session != nil {
		return fs.session.Close()
	}
	return nil
}

func parsePermissions(value string) (os.FileMode, error) {
	const (
		permissionCount     = 9
		permissionsPerGroup = 3
		executeIndex        = permissionsPerGroup - 1
	)
	if len(value) < permissionCount+1 {
		return 0, fmt.Errorf(invalidPermissionsFormat, value)
	}
	var mode os.FileMode
	for i, char := range value[1 : permissionCount+1] {
		expected := "rwx"[i%permissionsPerGroup]
		switch {
		case char == rune(expected):
			mode |= 1 << (permissionCount - 1 - i)
		case char == '-':
		case i%permissionsPerGroup == executeIndex && (char == 's' || char == 't'):
			mode |= 1 << (permissionCount - 1 - i)
		case i%permissionsPerGroup == executeIndex && (char == 'S' || char == 'T'):
		default:
			return 0, fmt.Errorf(invalidPermissionsFormat, value)
		}
	}
	return mode, nil
}

func (fs *ShellFS) setTempMode(tmpPath string, mode os.FileMode) error {
	if err := fs.session.Run(fmt.Sprintf("chmod %03o %s", mode.Perm(), shellQuote(tmpPath))); err != nil {
		return errors.Join(fmt.Errorf("failed to set permissions on %s: %w", tmpPath, err), fs.Remove(tmpPath))
	}
	return nil
}
