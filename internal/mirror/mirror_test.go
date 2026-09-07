package mirror

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fingon/go-filemirror/internal/fs"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

type fakeReadWriter struct {
	missingPaths      map[string]bool
	defaultMtime      time.Time
	defaultSize       int64
	sizeByPath        map[string]int64
	dataByPath        map[string][]byte
	statCalls         int
	removeCalls       int
	writeByPath       map[string]int
	writtenDataByPath map[string][]byte
	copyFromByPath    map[string]int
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
	sizeBytes := f.defaultSize
	if f.sizeByPath != nil {
		if configuredSizeBytes, ok := f.sizeByPath[path]; ok {
			sizeBytes = configuredSizeBytes
		}
	}
	return &fs.FileInfo{Name: filepath.Base(path), Size: sizeBytes, ModTime: modTime}, nil
}

func (f *fakeReadWriter) Read(path string) ([]byte, error) {
	if f.dataByPath != nil {
		if data, ok := f.dataByPath[path]; ok {
			return data, nil
		}
	}
	return []byte("data"), nil
}

func (f *fakeReadWriter) Write(path string, data []byte, mtime time.Time, mode os.FileMode) error {
	if f.writeByPath == nil {
		f.writeByPath = make(map[string]int)
	}
	if f.writtenDataByPath == nil {
		f.writtenDataByPath = make(map[string][]byte)
	}
	f.writeByPath[path]++
	f.writtenDataByPath[path] = append([]byte(nil), data...)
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
	if f.dataByPath != nil {
		if data, ok := f.dataByPath[path]; ok {
			_, err := w.Write(data)
			return err
		}
	}
	return nil
}

func (f *fakeReadWriter) CopyFrom(r io.Reader, path string, mtime time.Time, mode os.FileMode) error {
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

type fakeConflictHandler struct {
	canPrompt bool
	answer    bool
	conflicts []RemoteConflict
}

func (h *fakeConflictHandler) CanPrompt() bool {
	return h.canPrompt
}

func (h *fakeConflictHandler) ConfirmPropagation(conflict RemoteConflict) (bool, error) {
	h.conflicts = append(h.conflicts, conflict)
	return h.answer, nil
}

func newTestMirror(local, remote fs.ReadWriter, options Options) *Mirror {
	return NewMirror(Config{
		Local:      local,
		Remote:     remote,
		LocalPath:  "/local",
		RemotePath: "/remote",
		Options:    options,
	})
}

func newTestMirrorWithConflictHandler(local, remote fs.ReadWriter, options Options, conflictHandler ConflictHandler) *Mirror {
	return NewMirror(Config{
		Local:           local,
		Remote:          remote,
		LocalPath:       "/local",
		RemotePath:      "/remote",
		Options:         options,
		ConflictHandler: conflictHandler,
	})
}

func TestExpandFiles_RegexpSubdirMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".zsh", "foo", "bar"))
	writeFile(t, filepath.Join(root, ".zsh", "baz"))

	m := NewMirror(Config{
		Local:      fs.NewLocalFS(),
		Remote:     fs.NewLocalFS(),
		LocalPath:  root,
		RemotePath: root,
		Options:    Options{Jobs: 1},
	})

	files, err := m.ExpandFiles([]string{".zsh/R:^foo/bar$"})
	assert.NilError(t, err)

	sort.Strings(files)
	assert.Check(t, cmp.DeepEqual(files, []string{filepath.ToSlash(".zsh/foo/bar")}))
}

func TestExpandFiles_RegexpRootOnlyMatch(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".zsh", "foo", "bar"))
	writeFile(t, filepath.Join(root, ".zsh", "abc_123"))

	m := NewMirror(Config{
		Local:      fs.NewLocalFS(),
		Remote:     fs.NewLocalFS(),
		LocalPath:  root,
		RemotePath: root,
		Options:    Options{Jobs: 1},
	})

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

	m := NewMirror(Config{
		Local:      fs.NewLocalFS(),
		Remote:     fs.NewLocalFS(),
		LocalPath:  root,
		RemotePath: root,
		Options:    Options{Jobs: 1},
	})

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

	m := newTestMirror(local, remote, Options{Jobs: 1})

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

	m := newTestMirror(local, remote, Options{DryRun: true, Jobs: 1})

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

			m := newTestMirror(local, remote, Options{Jobs: 1})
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

func TestSync_UnidirectionalSkipsNewerRemoteWithDifferentSize(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  20,
	}

	var logOutput bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))
	defer slog.SetDefault(defaultLogger)

	handler := &fakeConflictHandler{canPrompt: true, answer: true}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Unidirectional: true, Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Equal(t, len(handler.conflicts), 0)
	assert.Assert(t, strings.Contains(logOutput.String(), remoteNewerWarning))
}

func TestSync_NonTerminalSkipsNewerRemoteWithDifferentSize(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  20,
	}

	var logOutput bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))
	defer slog.SetDefault(defaultLogger)

	handler := &fakeConflictHandler{canPrompt: false, answer: true}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Equal(t, local.writeByPath["/local/foo/bar"], 0)
	assert.Equal(t, len(handler.conflicts), 0)
	assert.Assert(t, strings.Contains(logOutput.String(), remoteNewerWarning))
}

func TestSync_PromptsWithDiffAndPropagatesNewerRemoteToSource(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  4,
		dataByPath: map[string][]byte{
			"/local/foo/bar": []byte("one\nsame\n"),
		},
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  6,
		dataByPath: map[string][]byte{
			"/remote/foo/bar": []byte("two\nsame\n"),
		},
	}

	handler := &fakeConflictHandler{canPrompt: true, answer: true}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Equal(t, local.writeByPath["/local/foo/bar"], 1)
	assert.DeepEqual(t, local.writtenDataByPath["/local/foo/bar"], []byte("two\nsame\n"))
	assert.Equal(t, len(handler.conflicts), 1)
	assert.Assert(t, strings.Contains(handler.conflicts[0].Diff, "--- /local/foo/bar\n+++ /remote/foo/bar\n"))
	assert.Assert(t, strings.Contains(handler.conflicts[0].Diff, "-one\n+two\n same\n"))
}

func TestSync_PromptDeclineSkipsNewerRemoteWithDifferentSize(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
		dataByPath: map[string][]byte{
			"/local/foo/bar": []byte("local\n"),
		},
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  20,
		dataByPath: map[string][]byte{
			"/remote/foo/bar": []byte("remote\n"),
		},
	}

	handler := &fakeConflictHandler{canPrompt: true, answer: false}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Equal(t, local.writeByPath["/local/foo/bar"], 0)
	assert.Equal(t, len(handler.conflicts), 1)
}

func TestSync_ForceOverwritesNewerRemoteWithDifferentSize(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  20,
	}

	handler := &fakeConflictHandler{canPrompt: true, answer: false}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Force: true, Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 1)
	assert.Equal(t, len(handler.conflicts), 0)
}

func TestSync_SkipsNewerRemoteWithSameSize(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  10,
	}

	var logOutput bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))
	defer slog.SetDefault(defaultLogger)

	m := newTestMirror(local, remote, Options{Jobs: 1})

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Assert(t, !strings.Contains(logOutput.String(), remoteNewerWarning))
}

func TestSync_BidirectionalCopiesNewerRemoteToLocal(t *testing.T) {
	local := &fakeReadWriter{
		defaultMtime: time.Unix(10, 0),
		defaultSize:  10,
	}
	remote := &fakeReadWriter{
		defaultMtime: time.Unix(20, 0),
		defaultSize:  20,
	}

	var logOutput bytes.Buffer
	defaultLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))
	defer slog.SetDefault(defaultLogger)

	handler := &fakeConflictHandler{canPrompt: true, answer: false}
	m := newTestMirrorWithConflictHandler(local, remote, Options{Bidirectional: true, Jobs: 1}, handler)

	err := m.Sync([]string{"foo/bar"})
	assert.NilError(t, err)
	assert.Equal(t, totalCopyFrom(remote), 0)
	assert.Equal(t, local.writeByPath["/local/foo/bar"], 1)
	assert.Equal(t, len(handler.conflicts), 0)
	assert.Assert(t, !strings.Contains(logOutput.String(), remoteNewerWarning))
}

func totalCopyFrom(f *fakeReadWriter) int {
	totalCopyFrom := 0
	for _, calls := range f.copyFromByPath {
		totalCopyFrom += calls
	}
	return totalCopyFrom
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	assert.NilError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	assert.NilError(t, os.WriteFile(path, []byte("x"), 0o644))
}

func TestSync_CopyPermissions(t *testing.T) {
	const (
		filename                  = "file"
		localMode     os.FileMode = 0o751
		remoteMode    os.FileMode = 0o666
		localContent              = "local"
		remoteContent             = "remote"
	)
	for _, tt := range []struct {
		name                                         string
		remoteTimeSec                                int64
		missing, bidirectional, dryRun, acceptRemote bool
		wantLocal, wantRemote                        string
		wantRemoteMode                               os.FileMode
	}{
		{name: "new", missing: true, wantLocal: localContent, wantRemote: localContent, wantRemoteMode: localMode},
		{name: "updated", remoteTimeSec: 1, wantLocal: localContent, wantRemote: localContent, wantRemoteMode: localMode},
		{name: "equal timestamps", remoteTimeSec: 2, wantLocal: localContent, wantRemote: remoteContent, wantRemoteMode: remoteMode},
		{name: "remote newer skipped", remoteTimeSec: 3, wantLocal: localContent, wantRemote: remoteContent, wantRemoteMode: remoteMode},
		{name: "bidirectional", remoteTimeSec: 3, bidirectional: true, wantLocal: remoteContent, wantRemote: remoteContent, wantRemoteMode: remoteMode},
		{name: "accepted remote", remoteTimeSec: 3, acceptRemote: true, wantLocal: remoteContent, wantRemote: remoteContent, wantRemoteMode: remoteMode},
		{name: "dry run", remoteTimeSec: 1, dryRun: true, wantLocal: localContent, wantRemote: remoteContent, wantRemoteMode: remoteMode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			localDir, remoteDir := t.TempDir(), t.TempDir()
			localPath, remotePath := filepath.Join(localDir, filename), filepath.Join(remoteDir, filename)
			assert.NilError(t, os.WriteFile(localPath, []byte(localContent), localMode))
			assert.NilError(t, os.Chmod(localPath, localMode))
			assert.NilError(t, os.Chtimes(localPath, time.Unix(2, 0), time.Unix(2, 0)))
			if !tt.missing {
				assert.NilError(t, os.WriteFile(remotePath, []byte(remoteContent), remoteMode))
				assert.NilError(t, os.Chmod(remotePath, remoteMode))
				assert.NilError(t, os.Chtimes(remotePath, time.Unix(tt.remoteTimeSec, 0), time.Unix(tt.remoteTimeSec, 0)))
			}
			m := NewMirror(Config{
				Local: fs.NewLocalFS(), Remote: fs.NewLocalFS(), LocalPath: localDir, RemotePath: remoteDir,
				Options:         Options{Jobs: 1, Bidirectional: tt.bidirectional, DryRun: tt.dryRun, Unidirectional: !tt.acceptRemote},
				ConflictHandler: &fakeConflictHandler{canPrompt: true, answer: tt.acceptRemote},
			})
			assert.NilError(t, m.Sync([]string{filename}))
			for _, check := range []struct {
				path, content string
				mode          os.FileMode
			}{
				{localPath, tt.wantLocal, localMode}, {remotePath, tt.wantRemote, tt.wantRemoteMode},
			} {
				data, err := os.ReadFile(check.path)
				assert.NilError(t, err)
				assert.Equal(t, string(data), check.content)
				info, err := os.Stat(check.path)
				assert.NilError(t, err)
				assert.Equal(t, info.Mode().Perm(), check.mode)
			}
		})
	}
}
