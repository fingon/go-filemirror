package fs

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
)

func TestLocalFS_StagedReplace(t *testing.T) {
	tests := []struct {
		name   string
		run    func(*LocalFS, string, []byte, time.Time) error
		target string
		data   []byte
		mtime  time.Time
	}{
		{
			name: "write",
			run: func(fs *LocalFS, target string, data []byte, mtime time.Time) error {
				return fs.Write(target, data, mtime, 0o755)
			},
			target: "a/b/file.txt",
			data:   []byte("write-data"),
			mtime:  time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC),
		},
		{
			name: "copy from",
			run: func(fs *LocalFS, target string, data []byte, mtime time.Time) error {
				return fs.CopyFrom(bytes.NewReader(data), target, mtime, 0o755)
			},
			target: "c/d/file2.txt",
			data:   []byte("copy-data"),
			mtime:  time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			fs := NewLocalFS()
			targetPath := filepath.Join(root, filepath.FromSlash(tt.target))
			assert.NilError(t, os.MkdirAll(filepath.Dir(targetPath), 0o755))
			assert.NilError(t, os.WriteFile(targetPath, []byte("old"), 0o644))

			err := tt.run(fs, targetPath, tt.data, tt.mtime)
			assert.NilError(t, err)

			gotData, err := os.ReadFile(targetPath)
			assert.NilError(t, err)
			assert.DeepEqual(t, gotData, tt.data)

			info, err := os.Stat(targetPath)
			assert.NilError(t, err)
			assert.Equal(t, info.ModTime().Unix(), tt.mtime.Unix())

			tmpPath := filepath.Join(filepath.Dir(targetPath), ".filemirror."+filepath.Base(targetPath))
			_, err = os.Stat(tmpPath)
			assert.Assert(t, os.IsNotExist(err), "expected temp file to be removed")
		})
	}
}

func TestLocalFS_Permissions(t *testing.T) {
	const filename = "file"
	for _, mode := range []os.FileMode{0o755, 0o664, 0o666, 0o400, 0} {
		for _, existing := range []bool{false, true} {
			for _, streaming := range []bool{false, true} {
				t.Run(fmt.Sprintf("%03o/existing=%t/streaming=%t", mode, existing, streaming), func(t *testing.T) {
					root := t.TempDir()
					target := filepath.Join(root, filename)
					fs := NewLocalFS()
					if existing {
						assert.NilError(t, os.WriteFile(target, []byte("old"), 0o777))
					}
					data := []byte("new content")
					mtime := time.Unix(1234567890, 0)
					var err error
					if streaming {
						err = fs.CopyFrom(bytes.NewReader(data), target, mtime, mode)
					} else {
						err = fs.Write(target, data, mtime, mode)
					}
					assert.NilError(t, err)
					info, err := fs.Stat(target)
					assert.NilError(t, err)
					assert.Equal(t, info.Mode, mode)
					assert.Equal(t, info.ModTime.Unix(), mtime.Unix())
					entries, err := fs.ReadDir(root)
					assert.NilError(t, err)
					assert.Equal(t, len(entries), 1)
					assert.Equal(t, entries[0].Mode, mode)
					assert.NilError(t, os.Chmod(target, 0o600))
					got, err := os.ReadFile(target)
					assert.NilError(t, err)
					assert.DeepEqual(t, got, data)
				})
			}
		}
	}
}
