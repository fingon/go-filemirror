package fs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"gotest.tools/v3/assert"
)

type fakeSFTPClient struct {
	files          map[string][]byte
	modTimes       map[string]time.Time
	modes          map[string]os.FileMode
	chmodErr       error
	actions        []string
	posixRenameErr error
}

func newFakeSFTPClient() *fakeSFTPClient {
	return &fakeSFTPClient{
		files:    make(map[string][]byte),
		modes:    make(map[string]os.FileMode),
		modTimes: make(map[string]time.Time),
	}
}

func (c *fakeSFTPClient) Stat(path string) (os.FileInfo, error) {
	if _, ok := c.files[path]; !ok {
		return nil, os.ErrNotExist
	}
	return fakeFileInfo{name: c.base(path), modTime: c.modTimes[path], mode: c.modes[path]}, nil
}

func (c *fakeSFTPClient) Open(path string) (sftpFile, error) {
	data, ok := c.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	c.actions = append(c.actions, "open:"+path)
	return &fakeSFTPReadFile{reader: bytes.NewReader(data)}, nil
}

func (c *fakeSFTPClient) Create(path string) (sftpFile, error) {
	c.actions = append(c.actions, "create:"+path)
	return &fakeSFTPWriteFile{
		path:   path,
		client: c,
	}, nil
}

func (c *fakeSFTPClient) Chtimes(path string, _, mtime time.Time) error {
	c.actions = append(c.actions, "chtimes:"+path)
	c.modTimes[path] = mtime
	return nil
}

func (c *fakeSFTPClient) RemoveDirectory(path string) error {
	c.actions = append(c.actions, "removedir:"+path)
	delete(c.files, path)
	delete(c.modTimes, path)
	return nil
}

func (c *fakeSFTPClient) Remove(path string) error {
	c.actions = append(c.actions, "remove:"+path)
	delete(c.files, path)
	delete(c.modTimes, path)
	return nil
}

func (c *fakeSFTPClient) ReadDir(path string) ([]os.FileInfo, error) {
	return nil, nil
}

func (c *fakeSFTPClient) MkdirAll(path string) error {
	c.actions = append(c.actions, "mkdir:"+path)
	return nil
}

func (c *fakeSFTPClient) PosixRename(oldname, newname string) error {
	c.actions = append(c.actions, "rename:"+oldname+"->"+newname)
	if c.posixRenameErr != nil {
		return c.posixRenameErr
	}
	data := c.files[oldname]
	mtime := c.modTimes[oldname]
	c.modes[newname] = c.modes[oldname]
	c.files[newname] = data
	c.modTimes[newname] = mtime
	delete(c.files, oldname)
	delete(c.modTimes, oldname)
	return nil
}

func (c *fakeSFTPClient) Close() error {
	return nil
}

func (c *fakeSFTPClient) base(pathValue string) string {
	return path.Base(pathValue)
}

type fakeSFTPWriteFile struct {
	path   string
	client *fakeSFTPClient
	buf    bytes.Buffer
}

func (f *fakeSFTPWriteFile) Read(p []byte) (int, error) {
	return 0, io.EOF
}

func (f *fakeSFTPWriteFile) Write(p []byte) (int, error) {
	return f.buf.Write(p)
}

func (f *fakeSFTPWriteFile) Close() error {
	f.client.files[f.path] = append([]byte(nil), f.buf.Bytes()...)
	return nil
}

type fakeSFTPReadFile struct {
	reader *bytes.Reader
}

func (f *fakeSFTPReadFile) Read(p []byte) (int, error) {
	return f.reader.Read(p)
}

func (f *fakeSFTPReadFile) Write(p []byte) (int, error) {
	return 0, errors.New("read-only")
}

func (f *fakeSFTPReadFile) Close() error {
	return nil
}

type fakeFileInfo struct {
	name    string
	mode    os.FileMode
	modTime time.Time
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return f.modTime }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

func TestSFTPFS_StagedReplace(t *testing.T) {
	tests := []struct {
		name             string
		run              func(*SFTPFS, string, []byte, time.Time) error
		renameErr        error
		expectErr        bool
		expectRemoveTemp bool
	}{
		{
			name: "write",
			run: func(fs *SFTPFS, target string, data []byte, mtime time.Time) error {
				return fs.Write(target, data, mtime, 0o755)
			},
		},
		{
			name: "copy from",
			run: func(fs *SFTPFS, target string, data []byte, mtime time.Time) error {
				return fs.CopyFrom(bytes.NewReader(data), target, mtime, 0o755)
			},
		},
		{
			name:      "rename error cleans temp",
			renameErr: errors.New("posix rename unsupported"),
			run: func(fs *SFTPFS, target string, data []byte, mtime time.Time) error {
				return fs.Write(target, data, mtime, 0o755)
			},
			expectErr:        true,
			expectRemoveTemp: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newFakeSFTPClient()
			client.posixRenameErr = tt.renameErr
			fs := newSFTPFSWithClient(client)

			target := "/remote/dir/file.txt"
			temp := "/remote/dir/.filemirror.file.txt"
			mtime := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
			data := []byte("payload")

			err := tt.run(fs, target, data, mtime)
			if tt.expectErr {
				assert.Assert(t, err != nil, "expected error")
			} else {
				assert.NilError(t, err)
			}

			assert.Equal(t, client.actions[0], "mkdir:/remote/dir")
			assert.Equal(t, client.actions[1], "create:"+temp)
			assert.Equal(t, client.actions[2], "chtimes:"+temp)
			assert.Equal(t, client.actions[3], "chmod:"+temp)
			assert.Equal(t, client.actions[4], "rename:"+temp+"->"+target)

			if tt.expectErr {
				if tt.expectRemoveTemp {
					assert.Equal(t, client.actions[5], "remove:"+temp)
				}
				_, ok := client.files[target]
				assert.Assert(t, !ok, "did not expect final file when replace fails")
				return
			}

			assert.DeepEqual(t, client.files[target], data)
			assert.Equal(t, client.modTimes[target].Unix(), mtime.Unix())
			_, ok := client.files[temp]
			assert.Assert(t, !ok, "expected temp file to be removed after rename")
		})
	}
}

func (c *fakeSFTPClient) Chmod(path string, mode os.FileMode) error {
	c.actions = append(c.actions, "chmod:"+path)
	if c.chmodErr != nil {
		return c.chmodErr
	}
	c.modes[path] = mode
	return nil
}

func TestSFTPFS_Permissions(t *testing.T) {
	const target = "/file"
	const temp = "/.filemirror.file"
	permissionErr := errors.New("chmod denied")
	for _, mode := range []os.FileMode{0o755, 0o664, 0o666, 0o400, 0} {
		for _, fail := range []bool{false, true} {
			for _, streaming := range []bool{false, true} {
				t.Run(fmt.Sprintf("%03o/fail=%t/streaming=%t", mode, fail, streaming), func(t *testing.T) {
					client := newFakeSFTPClient()
					old := []byte("old")
					client.files[target] = old
					if fail {
						client.chmodErr = permissionErr
					}
					fs := newSFTPFSWithClient(client)
					var err error
					if streaming {
						err = fs.CopyFrom(strings.NewReader("new"), target, time.Now(), mode)
					} else {
						err = fs.Write(target, []byte("new"), time.Now(), mode)
					}
					if fail {
						assert.Assert(t, errors.Is(err, permissionErr))
						assert.DeepEqual(t, client.files[target], old)
					} else {
						assert.NilError(t, err)
						info, err := fs.Stat(target)
						assert.NilError(t, err)
						assert.Equal(t, info.Mode, mode)
					}
					_, exists := client.files[temp]
					assert.Assert(t, !exists)
				})
			}
		}
	}
}
