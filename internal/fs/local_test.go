package fs

import (
	"bytes"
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
				return fs.Write(target, data, mtime)
			},
			target: "a/b/file.txt",
			data:   []byte("write-data"),
			mtime:  time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC),
		},
		{
			name: "copy from",
			run: func(fs *LocalFS, target string, data []byte, mtime time.Time) error {
				return fs.CopyFrom(bytes.NewReader(data), target, mtime)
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
