package mirror

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/fingon/go-filemirror/internal/fs"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

type fakeReadWriter struct {
	missingPaths   map[string]bool
	defaultMtime   time.Time
	statCalls      int
	removeCalls    int
	copyFromByPath map[string]int
}

func (f *fakeReadWriter) Stat(path string) (*fs.FileInfo, error) {
	f.statCalls++
	if f.missingPaths != nil && f.missingPaths[path] {
		return nil, os.ErrNotExist
	}
	modTime := f.defaultMtime
	if modTime.IsZero() {
		modTime = time.Unix(1, 0)
	}
	return &fs.FileInfo{Name: filepath.Base(path), ModTime: modTime}, nil
}

func (f *fakeReadWriter) Read(path string) ([]byte, error) {
	return []byte("data"), nil
}

func (f *fakeReadWriter) Write(path string, data []byte, mtime time.Time) error {
	return nil
}

func (f *fakeReadWriter) Remove(path string) error {
	f.removeCalls++
	return nil
}

func (f *fakeReadWriter) ReadDir(path string) ([]*fs.FileInfo, error) {
	return nil, nil
}

func (f *fakeReadWriter) MkdirAll(path string) error {
	return nil
}

func (f *fakeReadWriter) Join(elem ...string) string {
	return path.Join(elem...)
}

func (f *fakeReadWriter) Base(p string) string {
	return path.Base(p)
}

func (f *fakeReadWriter) Dir(p string) string {
	return path.Dir(p)
}

func (f *fakeReadWriter) Rel(base, target string) (string, error) {
	return "", nil
}

func (f *fakeReadWriter) CopyTo(w io.Writer, path string) error {
	return nil
}

func (f *fakeReadWriter) CopyFrom(r io.Reader, path string, mtime time.Time) error {
	if f.copyFromByPath == nil {
		f.copyFromByPath = make(map[string]int)
	}
	_, _ = io.ReadAll(r)
	f.copyFromByPath[path]++
	return nil
}

func (f *fakeReadWriter) Close() error {
	return nil
}

func TestExpandFiles_RegexpSubdirMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".zsh", "foo", "bar"))
	writeFile(t, filepath.Join(root, ".zsh", "baz"))

	m := NewMirror(fs.NewLocalFS(), fs.NewLocalFS(), root, root, false, false, false, 1)

	files, err := m.ExpandFiles([]string{".zsh/R:^foo/bar$"})
	assert.NilError(t, err)

	sort.Strings(files)
	assert.Check(t, cmp.DeepEqual(files, []string{filepath.ToSlash(".zsh/foo/bar")}))
}

func TestExpandFiles_RegexpRootOnlyMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".zsh", "foo", "bar"))
	writeFile(t, filepath.Join(root, ".zsh", "abc_123"))

	m := NewMirror(fs.NewLocalFS(), fs.NewLocalFS(), root, root, false, false, false, 1)

	files, err := m.ExpandFiles([]string{".zsh/R:^[0-9a-z_]+$"})
	assert.NilError(t, err)

	sort.Strings(files)
	assert.Check(t, cmp.DeepEqual(files, []string{filepath.ToSlash(".zsh/abc_123"), filepath.ToSlash(".zsh/foo")}))
}

func TestExpandFiles_Glob(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "bar", "a.foo"))
	writeFile(t, filepath.Join(root, "bar", "b.foo"))
	writeFile(t, filepath.Join(root, "bar", "c.txt"))

	m := NewMirror(fs.NewLocalFS(), fs.NewLocalFS(), root, root, false, false, false, 1)

	files, err := m.ExpandFiles([]string{"bar/*.foo"})
	assert.NilError(t, err)

	sort.Strings(files)
	assert.Check(t, cmp.DeepEqual(files, []string{filepath.ToSlash("bar/a.foo"), filepath.ToSlash("bar/b.foo")}))
}

func TestSync_DeleteMissingRemoteTarget(t *testing.T) {
	remote := &fakeReadWriter{
		missingPaths: map[string]bool{
			"/remote/foo/bar": true,
		},
	}
	local := &fakeReadWriter{}

	m := NewMirror(local, remote, "/local", "/remote", false, false, false, 1)

	err := m.Sync([]string{"@foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, remote.statCalls, 1)
	assert.Equal(t, remote.removeCalls, 0)
}

func TestSync_DryRunDeleteMissingRemoteTarget(t *testing.T) {
	remote := &fakeReadWriter{
		missingPaths: map[string]bool{
			"/remote/foo/bar": true,
		},
	}
	local := &fakeReadWriter{}

	m := NewMirror(local, remote, "/local", "/remote", false, false, true, 1)

	err := m.Sync([]string{"@foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, remote.statCalls, 1)
	assert.Equal(t, remote.removeCalls, 0)
}

func TestSync_DeduplicateTargetsAndDetectConflicts(t *testing.T) {
	tests := []struct {
		name              string
		files             []string
		expectedRemove    int
		expectedCopyCount int
		expectErr         bool
	}{
		{
			name:              "deduplicate sync targets",
			files:             []string{"foo/bar", "foo/bar"},
			expectedRemove:    0,
			expectedCopyCount: 1,
		},
		{
			name:              "deduplicate delete targets",
			files:             []string{"@foo/bar", "@foo/bar"},
			expectedRemove:    1,
			expectedCopyCount: 0,
		},
		{
			name:              "conflict sync then delete",
			files:             []string{"foo/bar", "@foo/bar"},
			expectedRemove:    0,
			expectedCopyCount: 0,
			expectErr:         true,
		},
		{
			name:              "conflict delete then sync",
			files:             []string{"@foo/bar", "foo/bar"},
			expectedRemove:    0,
			expectedCopyCount: 0,
			expectErr:         true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remote := &fakeReadWriter{
				defaultMtime: time.Unix(0, 0),
			}
			local := &fakeReadWriter{
				defaultMtime: time.Unix(2, 0),
			}

			m := NewMirror(local, remote, "/local", "/remote", false, false, false, 1)
			err := m.Sync(tt.files)

			if tt.expectErr {
				assert.Assert(t, err != nil, "expected error")
				return
			}

			assert.NilError(t, err)
			assert.Equal(t, remote.removeCalls, tt.expectedRemove)
			totalCopyFrom := 0
			for _, calls := range remote.copyFromByPath {
				totalCopyFrom += calls
			}
			assert.Equal(t, totalCopyFrom, tt.expectedCopyCount)
		})
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	assert.NilError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	assert.NilError(t, os.WriteFile(path, []byte("x"), 0o644))
}
