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

func TestShellFS_Stat(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		testResp *FakeResponse
		statResp *FakeResponse
		lsResp   *FakeResponse
		want     *FileInfo
		wantErr  bool
	}{
		{
			name:     "regular file with stat --printf",
			path:     "/path/to/file.txt",
			testResp: &FakeResponse{Output: []byte("")},
			statResp: &FakeResponse{
				Output: []byte("644 100 1234567890\n"),
			},
			want: &FileInfo{
				Name:    "file.txt",
				Mode:    0o644,
				Size:    100,
				ModTime: time.Unix(1234567890, 0),
				IsDir:   false,
			},
		},
		{
			name:     "directory with stat --printf",
			path:     "/path/to/dir",
			testResp: &FakeResponse{Output: []byte("isdir")},
			statResp: &FakeResponse{
				Output: []byte("755 4096 1234567890\n"),
			},
			want: &FileInfo{
				Name:    "dir",
				Mode:    0o755,
				Size:    4096,
				ModTime: time.Unix(1234567890, 0),
				IsDir:   true,
			},
		},
		{
			name:     "file not found returns error",
			path:     "/nonexistent",
			testResp: &FakeResponse{Err: fmt.Errorf("exit status 1")},
			statResp: &FakeResponse{Output: []byte("")},
			lsResp:   &FakeResponse{Output: []byte("total 0")},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			if tt.testResp != nil {
				fake.SetResponse("test", tt.testResp)
			}
			if tt.statResp != nil {
				fake.SetResponse("stat", tt.statResp)
			}
			if tt.lsResp != nil {
				fake.SetResponse("ls", tt.lsResp)
			}

			fs := NewShellFSWithSession(fake)
			got, err := fs.Stat(tt.path)

			if tt.wantErr {
				assert.Assert(t, err != nil, "expected error")
				return
			}

			assert.NilError(t, err)
			assert.DeepEqual(t, tt.want, got)
		})
	}
}

func TestShellFS_Read(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		response *FakeResponse
		want     []byte
		wantErr  bool
	}{
		{
			name:     "read file successfully",
			path:     "/path/to/file.txt",
			response: &FakeResponse{Output: []byte("hello world")},
			want:     []byte("hello world"),
		},
		{
			name:     "read empty file",
			path:     "/path/to/empty",
			response: &FakeResponse{Output: []byte("")},
			want:     []byte(""),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			fake.SetResponse("cat", tt.response)

			fs := NewShellFSWithSession(fake)
			got, err := fs.Read(tt.path)

			if tt.wantErr {
				assert.Error(t, err, "expected error")
				return
			}

			assert.NilError(t, err)
			assert.DeepEqual(t, tt.want, got)
		})
	}
}

func TestShellFS_Write(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		data    []byte
		mtime   time.Time
		wantErr bool
	}{
		{
			name:  "write file successfully",
			path:  "/path/to/file.txt",
			data:  []byte("hello world"),
			mtime: time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC),
		},
		{
			name:  "write empty file",
			path:  "/path/to/empty",
			data:  []byte{},
			mtime: time.Now(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			fake.SetResponse("mkdir", &FakeResponse{})
			fake.SetResponse("touch", &FakeResponse{})
			fake.SetResponse("mv", &FakeResponse{})

			fs := NewShellFSWithSession(fake)
			err := fs.Write(tt.path, tt.data, tt.mtime, 0o755)

			if tt.wantErr {
				assert.Error(t, err, "expected error")
				return
			}

			assert.NilError(t, err)
			joined := strings.Join(fake.Commands, "\n")
			tmpPath := path.Dir(tt.path) + "/.filemirror." + path.Base(tt.path)
			assert.Assert(t, strings.Contains(joined, "touch -t"))
			assert.Assert(t, strings.Contains(joined, "'"+tmpPath+"'"))
			assert.Assert(t, strings.Contains(joined, "mv -f '"+tmpPath+"' '"+tt.path+"'"))
		})
	}
}

func TestShellFS_Remove(t *testing.T) {
	t.Run("remove file", func(t *testing.T) {
		fake := NewFakeSession()
		fake.SetResponse("rm", &FakeResponse{})

		fs := NewShellFSWithSession(fake)
		err := fs.Remove("/path/to/file.txt")

		assert.NilError(t, err)
		assert.Assert(t, len(fake.Commands) >= 1, "expected at least 1 command")
	})
}

func TestShellFS_MkdirAll(t *testing.T) {
	t.Run("create directory", func(t *testing.T) {
		fake := NewFakeSession()
		fake.SetResponse("mkdir", &FakeResponse{})

		fs := NewShellFSWithSession(fake)
		err := fs.MkdirAll("/path/to/dir")

		assert.NilError(t, err)
		assert.Assert(t, len(fake.Commands) >= 1, "expected at least 1 command")
	})
}

func TestShellFS_SetMtime(t *testing.T) {
	t.Run("set mtime", func(t *testing.T) {
		fake := NewFakeSession()
		fs := NewShellFSWithSession(fake)

		mtime := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
		err := fs.SetMtime("/path/to/file.txt", mtime)

		assert.NilError(t, err)
		assert.Assert(t, len(fake.Commands) >= 1, "expected at least 1 command")
	})
}

func TestShellFS_ReadDir(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		response *FakeResponse
		want     []*FileInfo
		wantErr  bool
	}{
		{
			name: "read directory with files",
			path: "/path/to/dir",
			response: &FakeResponse{
				Output: []byte("total 12\ndrwxr-xr-x  2 user group 4096 1234567890 .\ndrwxr-xr-x  2 user group 4096 1234567890 ..\n-rw-r--r--  1 user group   100 1234567890 file1.txt\n-rw-r--r--  1 user group   200 1234567891 file2.txt\n"),
			},
			want: []*FileInfo{
				{Name: "file1.txt", Mode: 0o644, Size: 100, ModTime: time.Unix(1234567890, 0), IsDir: false},
				{Name: "file2.txt", Mode: 0o644, Size: 200, ModTime: time.Unix(1234567891, 0), IsDir: false},
			},
		},
		{
			name: "read empty directory",
			path: "/path/to/empty",
			response: &FakeResponse{
				Output: []byte("total 0\n"),
			},
			want: []*FileInfo{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			fake.SetResponse("ls", tt.response)

			fs := NewShellFSWithSession(fake)
			got, err := fs.ReadDir(tt.path)

			if tt.wantErr {
				assert.Error(t, err, "expected error")
				return
			}

			assert.NilError(t, err)
			if len(got) != len(tt.want) {
				t.Errorf("got %d entries, want %d", len(got), len(tt.want))
				return
			}
			for i := range got {
				assert.Equal(t, tt.want[i].Mode, got[i].Mode, "mode mismatch")
				assert.Equal(t, tt.want[i].Name, got[i].Name, "name mismatch")
				assert.Equal(t, tt.want[i].Size, got[i].Size, "size mismatch")
				assert.Equal(t, tt.want[i].IsDir, got[i].IsDir, "isdir mismatch")
			}
		})
	}
}

func TestShellFS_CopyTo(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		response *FakeResponse
		wantData string
		wantErr  bool
	}{
		{
			name:     "copy file to writer",
			path:     "/path/to/file.txt",
			response: &FakeResponse{Output: []byte("file content")},
			wantData: "file content",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			fake.SetResponse("cat", tt.response)

			fs := NewShellFSWithSession(fake)
			var buf bytes.Buffer
			err := fs.CopyTo(&buf, tt.path)

			if tt.wantErr {
				assert.Error(t, err, "expected error")
				return
			}

			assert.NilError(t, err)
			assert.Equal(t, tt.wantData, buf.String())
		})
	}
}

func TestShellFS_CopyFrom(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		data    string
		mtime   time.Time
		wantErr bool
	}{
		{
			name:  "copy from reader",
			path:  "/path/to/file.txt",
			data:  "hello world",
			mtime: time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := NewFakeSession()
			fake.SetResponse("mkdir", &FakeResponse{})
			fake.SetResponse("touch", &FakeResponse{})
			fake.SetResponse("mv", &FakeResponse{})

			fs := NewShellFSWithSession(fake)
			reader := bytes.NewReader([]byte(tt.data))
			err := fs.CopyFrom(reader, tt.path, tt.mtime, 0o755)

			if tt.wantErr {
				assert.Error(t, err, "expected error")
				return
			}

			assert.NilError(t, err)
			joined := strings.Join(fake.Commands, "\n")
			tmpPath := path.Dir(tt.path) + "/.filemirror." + path.Base(tt.path)
			assert.Assert(t, strings.Contains(joined, "touch -t"))
			assert.Assert(t, strings.Contains(joined, "'"+tmpPath+"'"))
			assert.Assert(t, strings.Contains(joined, "mv -f '"+tmpPath+"' '"+tt.path+"'"))
		})
	}
}

func TestShellFS_PathHelpers(t *testing.T) {
	fake := NewFakeSession()
	fs := NewShellFSWithSession(fake)

	tests := []struct {
		name     string
		fn       func(string) string
		input    string
		expected string
	}{
		{
			name:     "Base",
			fn:       fs.Base,
			input:    "a/b.txt",
			expected: "b.txt",
		},
		{
			name:     "Dir",
			fn:       fs.Dir,
			input:    "a/b.txt",
			expected: "a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.fn(tt.input)
			assert.Equal(t, tt.expected, got)
		})
	}

	t.Run("Join", func(t *testing.T) {
		got := fs.Join("a", "b")
		assert.Equal(t, "a/b", got)
	})
}

func TestShellFS_Rel(t *testing.T) {
	fake := NewFakeSession()
	fs := NewShellFSWithSession(fake)

	tests := []struct {
		name    string
		base    string
		target  string
		want    string
		wantErr bool
	}{
		{
			name:   "simple relative",
			base:   "/a",
			target: "/a/b",
			want:   "b",
		},
		{
			name:    "not relative",
			base:    "/a",
			target:  "/b/c",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fs.Rel(tt.base, tt.target)
			if tt.wantErr {
				assert.Assert(t, err != nil, "expected error")
				return
			}
			assert.NilError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestShellFS_Close(t *testing.T) {
	t.Run("close calls session close", func(t *testing.T) {
		fake := NewFakeSession()
		fs := NewShellFSWithSession(fake)

		err := fs.Close()

		assert.NilError(t, err)
		assert.Assert(t, fake.closed, "expected session to be closed")
	})
}

var _ io.Closer = (*ShellFS)(nil)

func TestShellFS_Permissions(t *testing.T) {
	const target = "/file"
	const temp = "/.filemirror.file"
	permissionErr := fmt.Errorf("chmod denied")
	for _, streaming := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("streaming=%t/fail=%t", streaming, fail), func(t *testing.T) {
				session := NewFakeSession()
				if fail {
					session.SetResponse("chmod", &FakeResponse{Err: permissionErr})
				}
				fs := NewShellFSWithSession(session)
				var err error
				if streaming {
					err = fs.CopyFrom(strings.NewReader("data"), target, time.Now(), 0o767)
				} else {
					err = fs.Write(target, []byte("data"), time.Now(), 0o767)
				}
				if fail {
					assert.Assert(t, errors.Is(err, permissionErr))
				} else {
					assert.NilError(t, err)
				}
				commands := strings.Join(session.Commands, "\n")
				chmod := "chmod 767 '" + temp + "'"
				rename := "mv -f '" + temp + "' '" + target + "'"
				assert.Assert(t, strings.Contains(commands, chmod))
				if fail {
					assert.Assert(t, !strings.Contains(commands, rename))
					assert.Assert(t, strings.Contains(commands, "rm -f '"+temp+"'"))
				} else {
					assert.Assert(t, strings.Index(commands, chmod) < strings.Index(commands, rename))
				}
			})
		}
	}
}

func TestParsePermissions(t *testing.T) {
	for _, tt := range []struct {
		value   string
		mode    os.FileMode
		invalid bool
	}{
		{"-rwxr-xr-x", 0o755, false},
		{"-rw-rw-rw-", 0o666, false},
		{"-r--------", 0o400, false},
		{"----------", 0, false},
		{"-rwsr-Sr-t", 0o745, false},
		{"bad", 0, true},
		{"-rwx?wxrwx", 0, true},
	} {
		t.Run(tt.value, func(t *testing.T) {
			mode, err := parsePermissions(tt.value)
			if tt.invalid {
				assert.Assert(t, err != nil)
				return
			}
			assert.NilError(t, err)
			assert.Equal(t, mode, tt.mode)
		})
	}
}

func TestShellFS_StatInvalidMode(t *testing.T) {
	fake := NewFakeSession()
	fake.SetResponse("stat", &FakeResponse{Output: []byte("invalid 100 1234567890")})
	fs := NewShellFSWithSession(fake)
	_, err := fs.Stat("/file")
	assert.ErrorContains(t, err, "invalid permissions")
}
