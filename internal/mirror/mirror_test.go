package mirror

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/fingon/go-filemirror/internal/fs"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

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

func writeFile(t *testing.T, path string) {
	t.Helper()
	assert.NilError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	assert.NilError(t, os.WriteFile(path, []byte("x"), 0o644))
}
