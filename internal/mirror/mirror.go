package mirror

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fingon/go-filemirror/internal/fs"
	gotextdiff "github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"
	"golang.org/x/sync/errgroup"
)

const (
	remoteNewerWarning = "Remote file is newer and has a different size; skipping"
)

type Mirror struct {
	Local           fs.ReadWriter
	Remote          fs.ReadWriter
	LocalPath       string
	RemotePath      string
	ConflictHandler ConflictHandler
	Options
	dirCache sync.Map
	promptMu sync.Mutex
}

type Options struct {
	Bidirectional  bool `short:"b" long:"bidirectional" help:"Also sync remote to local if remote is newer"`
	Force          bool `short:"f" long:"force" help:"Overwrite newer remote files with different sizes in one-way mode"`
	Unidirectional bool `long:"unidirectional" help:"Skip newer remote files with different sizes without prompting"`
	Verbose        bool `short:"v" long:"verbose" help:"Enable verbose logging"`
	DryRun         bool `short:"n" long:"dry-run" help:"Show what would be done without doing it"`
	Jobs           int  `short:"j" long:"jobs" default:"0" help:"Number of parallel operations (default: number of CPU cores)"`
}

type Config struct {
	Local           fs.ReadWriter
	Remote          fs.ReadWriter
	LocalPath       string
	RemotePath      string
	Options         Options
	ConflictHandler ConflictHandler
}

type RemoteConflict struct {
	SrcPath      string
	DstPath      string
	SrcModTime   time.Time
	DstModTime   time.Time
	SrcSizeBytes int64
	DstSizeBytes int64
	Diff         string
}

type ConflictHandler interface {
	CanPrompt() bool
	ConfirmPropagation(conflict RemoteConflict) (bool, error)
}

func normalizeTargetKey(p string) string {
	return filepath.ToSlash(filepath.Clean(p))
}

func NewMirror(config Config) *Mirror {
	return &Mirror{
		Local:           config.Local,
		Remote:          config.Remote,
		LocalPath:       config.LocalPath,
		RemotePath:      config.RemotePath,
		Options:         config.Options,
		ConflictHandler: config.ConflictHandler,
	}
}

func (m *Mirror) ensureParentDir(dstFS fs.ReadWriter, dstPath string) error {
	dir := dstFS.Dir(dstPath)
	if dir == "" || dir == "." || dir == dstPath {
		return nil
	}

	var dirsToCreate []string
	current := dir
	for current != "" && current != "." && current != dstFS.Dir(current) {
		if _, loaded := m.dirCache.LoadOrStore(current, true); loaded {
			break
		}
		dirsToCreate = append([]string{current}, dirsToCreate...)
		current = dstFS.Dir(current)
	}

	for _, d := range dirsToCreate {
		if err := dstFS.MkdirAll(d); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", d, err)
		}
	}

	return nil
}

func (m *Mirror) Sync(files []string) error {
	expandedFiles, err := m.ExpandFiles(files)
	if err != nil {
		return fmt.Errorf("failed to expand files: %w", err)
	}

	type deleteTask struct {
		path string
	}

	type syncTask struct {
		srcPath string
		dstPath string
		srcFS   fs.ReadWriter
		dstFS   fs.ReadWriter
	}

	var deleteTasks []deleteTask
	var forwardSyncTasks []syncTask
	var reverseSyncTasks []syncTask
	syncSeen := make(map[string]struct{})
	deleteSeen := make(map[string]struct{})

	for _, file := range expandedFiles {
		if strings.HasPrefix(file, "@") {
			key := normalizeTargetKey(file[1:])
			if _, ok := syncSeen[key]; ok {
				return fmt.Errorf("conflicting operations for target %q: both sync and delete requested", key)
			}
			if _, ok := deleteSeen[key]; ok {
				continue
			}
			deleteSeen[key] = struct{}{}
			deleteTasks = append(deleteTasks, deleteTask{
				path: m.Remote.Join(m.RemotePath, key),
			})
			continue
		}

		key := normalizeTargetKey(file)
		if _, ok := deleteSeen[key]; ok {
			return fmt.Errorf("conflicting operations for target %q: both sync and delete requested", key)
		}
		if _, ok := syncSeen[key]; ok {
			continue
		}
		syncSeen[key] = struct{}{}

		localPath := m.Local.Join(m.LocalPath, key)
		if _, err := m.Local.Stat(localPath); err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("source file does not exist: %s", localPath)
			}
			return fmt.Errorf("failed to stat source file %s: %w", localPath, err)
		}

		remotePath := m.Remote.Join(m.RemotePath, key)

		forwardSyncTasks = append(forwardSyncTasks, syncTask{
			srcPath: localPath,
			dstPath: remotePath,
			srcFS:   m.Local,
			dstFS:   m.Remote,
		})

		if m.Bidirectional {
			reverseSyncTasks = append(reverseSyncTasks, syncTask{
				srcPath: remotePath,
				dstPath: localPath,
				srcFS:   m.Remote,
				dstFS:   m.Local,
			})
		}
	}

	eg, ctx := errgroup.WithContext(context.Background())
	eg.SetLimit(m.Jobs)

	for _, task := range deleteTasks {
		task := task
		eg.Go(func() error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if _, err := m.Remote.Stat(task.path); err != nil {
				if os.IsNotExist(err) {
					slog.Debug("Skip remove missing", "path", task.path)
					return nil
				}
				slog.Error("Failed to stat", "path", task.path, "err", err)
				return nil
			}
			if m.DryRun {
				slog.Info("Would remove", "path", task.path)
				return nil
			}
			if err := m.Remote.Remove(task.path); err != nil {
				slog.Error("Failed to remove", "path", task.path, "err", err)
				return nil
			}
			slog.Info("Removed", "path", task.path)
			return nil
		})
	}

	for _, task := range forwardSyncTasks {
		task := task
		eg.Go(func() error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if err := m.ensureParentDir(task.dstFS, task.dstPath); err != nil {
				return err
			}
			return m.syncFile(task.srcPath, task.dstPath)
		})
	}

	if err := eg.Wait(); err != nil {
		return err
	}

	if m.Bidirectional && len(reverseSyncTasks) > 0 {
		eg, ctx := errgroup.WithContext(context.Background())
		eg.SetLimit(m.Jobs)

		for _, task := range reverseSyncTasks {
			task := task
			eg.Go(func() error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if err := m.ensureParentDir(task.dstFS, task.dstPath); err != nil {
					return err
				}
				return m.syncFile(task.srcPath, task.dstPath)
			})
		}

		if err := eg.Wait(); err != nil {
			return err
		}
	}

	return nil
}

func (m *Mirror) ExpandFiles(files []string) ([]string, error) {
	var result []string

	for _, f := range files {
		prefix := ""
		if strings.HasPrefix(f, "@") {
			prefix = "@"
			f = f[1:]
		}

		base, pattern, ok := splitRegexpPath(f)
		if !ok {
			if hasGlob(f) {
				globPath := m.Local.Join(m.LocalPath, filepath.FromSlash(f))
				matches, err := filepath.Glob(globPath)
				if err != nil {
					return nil, fmt.Errorf("invalid glob %q: %w", f, err)
				}
				if len(matches) == 0 {
					if prefix == "" {
						result = append(result, f)
					}
					continue
				}
				for _, match := range matches {
					relFromLocal, err := m.Local.Rel(m.LocalPath, match)
					if err != nil {
						return nil, fmt.Errorf("failed to get local-relative path for %s: %w", match, err)
					}
					result = append(result, prefix+relFromLocal)
				}
				continue
			}

			result = append(result, prefix+f)
			continue
		}

		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid regexp %q: %w", pattern, err)
		}

		basePath := m.Local.Join(m.LocalPath, filepath.FromSlash(base))
		info, err := m.Local.Stat(basePath)
		if err != nil {
			return nil, fmt.Errorf("failed to stat local directory %s: %w", basePath, err)
		}
		if !info.IsDir {
			return nil, fmt.Errorf("regexp base path is not a directory: %s", basePath)
		}

		if err := m.expandRegexpPath(basePath, basePath, re, prefix, &result); err != nil {
			return nil, err
		}
	}

	return result, nil
}

func hasGlob(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

func splitRegexpPath(path string) (base, pattern string, ok bool) {
	normalized := filepath.ToSlash(path)
	parts := strings.Split(normalized, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, "R:") {
			base = strings.Join(parts[:i], "/")
			pattern = strings.Join(parts[i:], "/")[2:]
			return base, pattern, true
		}
	}
	return "", "", false
}

func (m *Mirror) expandRegexpPath(baseRoot, dirPath string, re *regexp.Regexp, prefix string, result *[]string) error {
	entries, err := m.Local.ReadDir(dirPath)
	if err != nil {
		return fmt.Errorf("failed to read local directory %s: %w", dirPath, err)
	}

	for _, entry := range entries {
		entryPath := m.Local.Join(dirPath, entry.Name)

		relFromBase, err := m.Local.Rel(baseRoot, entryPath)
		if err != nil {
			return fmt.Errorf("failed to get relative path for %s: %w", entryPath, err)
		}
		relMatch := filepath.ToSlash(relFromBase)

		if re.MatchString(relMatch) {
			relFromLocal, err := m.Local.Rel(m.LocalPath, entryPath)
			if err != nil {
				return fmt.Errorf("failed to get local-relative path for %s: %w", entryPath, err)
			}
			*result = append(*result, prefix+relFromLocal)
		}

		if entry.IsDir {
			if err := m.expandRegexpPath(baseRoot, entryPath, re, prefix, result); err != nil {
				return err
			}
		}
	}

	return nil
}

func (m *Mirror) syncFile(srcPath, dstPath string) error {
	srcIsRemote := m.isRemotePath(srcPath)

	var srcFS, dstFS fs.ReadWriter
	var srcPathForStat, dstPathForStat string

	if srcIsRemote {
		srcFS = m.Remote
		dstFS = m.Local
		srcPathForStat = srcPath
		dstPathForStat = dstPath
	} else {
		srcFS = m.Local
		dstFS = m.Remote
		srcPathForStat = srcPath
		dstPathForStat = dstPath
	}

	srcInfo, err := srcFS.Stat(srcPathForStat)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("failed to stat %s: %w", srcPathForStat, err)
	}

	if srcInfo.IsDir {
		return m.syncDirectory(srcPath, dstPath, srcIsRemote)
	}

	dstInfo, err := dstFS.Stat(dstPathForStat)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Error("Failed to stat", "path", dstPathForStat, "err", err)
		}
	}

	slog.Debug("comparing times", "src", srcPathForStat, "srcTime", srcInfo.ModTime, "dst", dstPathForStat)

	if dstInfo != nil {
		slog.Debug("dst time", "dst", dstPathForStat, "dstTime", dstInfo.ModTime)
		srcTime := srcInfo.ModTime.Truncate(time.Second)
		dstTime := dstInfo.ModTime.Truncate(time.Second)
		hasOneWayRemoteChange := m.hasOneWayRemoteChange(srcIsRemote, srcInfo, dstInfo, srcTime, dstTime)
		if hasOneWayRemoteChange {
			if !m.Force {
				propagateToSrc, err := m.confirmRemotePropagation(srcFS, dstFS, srcPathForStat, dstPathForStat, srcInfo, dstInfo)
				if err != nil {
					return err
				}
				if propagateToSrc {
					if m.DryRun {
						slog.Info("Would copy from remote", "src", dstPath, "dst", srcPath)
						return nil
					}
					if err := m.copyFile(dstFS, srcFS, dstPath, srcPath, dstInfo.ModTime, srcInfo.Mode); err != nil {
						return fmt.Errorf("failed to copy %s -> %s: %w", dstPath, srcPath, err)
					}
					slog.Info("Copied from remote", "src", dstPath, "dst", srcPath)
				}
				return nil
			}
		}
		if !srcTime.After(dstTime) && !hasOneWayRemoteChange {
			slog.Debug("not newer than destination, skipping", "src", srcPath, "dst", dstPath)
			return nil
		}
	}

	if m.DryRun {
		slog.Info("Would copy", "src", srcPath, "dst", dstPath)
		return nil
	}

	mode := srcInfo.Mode
	if srcIsRemote && dstInfo != nil {
		mode = dstInfo.Mode
	}
	if err := m.copyFile(srcFS, dstFS, srcPath, dstPath, srcInfo.ModTime, mode); err != nil {
		return fmt.Errorf("failed to copy %s -> %s: %w", srcPath, dstPath, err)
	}

	copyMessage := "Copied to remote"
	if srcIsRemote {
		copyMessage = "Copied from remote"
	}
	slog.Info(copyMessage, "src", srcPath, "dst", dstPath)
	return nil
}

func (m *Mirror) hasOneWayRemoteChange(srcIsRemote bool, srcInfo, dstInfo *fs.FileInfo, srcTime, dstTime time.Time) bool {
	return !srcIsRemote &&
		!m.Bidirectional &&
		dstTime.After(srcTime) &&
		dstInfo.Size != srcInfo.Size
}

func (m *Mirror) confirmRemotePropagation(srcFS, dstFS fs.ReadWriter, srcPath, dstPath string, srcInfo, dstInfo *fs.FileInfo) (bool, error) {
	if m.Unidirectional {
		m.logRemoteNewerWarning(srcPath, dstPath, srcInfo, dstInfo)
		return false, nil
	}

	handler := m.ConflictHandler
	if handler == nil {
		handler = NewTerminalConflictHandler(os.Stdin, os.Stderr)
	}
	if !handler.CanPrompt() {
		m.logRemoteNewerWarning(srcPath, dstPath, srcInfo, dstInfo)
		return false, nil
	}

	m.promptMu.Lock()
	defer m.promptMu.Unlock()

	diff, err := m.diffFiles(srcFS, dstFS, srcPath, dstPath)
	if err != nil {
		return false, err
	}

	return handler.ConfirmPropagation(RemoteConflict{
		SrcPath:      srcPath,
		DstPath:      dstPath,
		SrcModTime:   srcInfo.ModTime,
		DstModTime:   dstInfo.ModTime,
		SrcSizeBytes: srcInfo.Size,
		DstSizeBytes: dstInfo.Size,
		Diff:         diff,
	})
}

func (m *Mirror) logRemoteNewerWarning(srcPath, dstPath string, srcInfo, dstInfo *fs.FileInfo) {
	slog.Warn(remoteNewerWarning,
		"localPath", srcPath,
		"remotePath", dstPath,
		"localMtime", srcInfo.ModTime,
		"remoteMtime", dstInfo.ModTime,
		"localSizeBytes", srcInfo.Size,
		"remoteSizeBytes", dstInfo.Size,
	)
}

func (m *Mirror) diffFiles(srcFS, dstFS fs.ReadWriter, srcPath, dstPath string) (string, error) {
	srcData, err := srcFS.Read(srcPath)
	if err != nil {
		return "", fmt.Errorf("failed to read source file %s for diff: %w", srcPath, err)
	}

	dstData, err := dstFS.Read(dstPath)
	if err != nil {
		return "", fmt.Errorf("failed to read destination file %s for diff: %w", dstPath, err)
	}

	srcContent := string(srcData)
	dstContent := string(dstData)
	edits := myers.ComputeEdits(span.URIFromPath(srcPath), srcContent, dstContent)
	return fmt.Sprint(gotextdiff.ToUnified(srcPath, dstPath, srcContent, edits)), nil
}

func (m *Mirror) syncDirectory(srcPath, dstPath string, srcIsRemote bool) error {
	var srcFS, dstFS fs.ReadWriter
	if srcIsRemote {
		srcFS = m.Remote
		dstFS = m.Local
	} else {
		srcFS = m.Local
		dstFS = m.Remote
	}

	entries, err := srcFS.ReadDir(srcPath)
	if err != nil {
		return fmt.Errorf("failed to read directory %s: %w", srcPath, err)
	}

	for _, e := range entries {
		srcChild := srcFS.Join(srcPath, e.Name)
		dstChild := dstFS.Join(dstPath, e.Name)

		if e.IsDir {
			if err := dstFS.MkdirAll(dstChild); err != nil {
				return fmt.Errorf("failed to create directory %s: %w", dstChild, err)
			}
			if err := m.syncDirectory(srcChild, dstChild, srcIsRemote); err != nil {
				return err
			}
		} else {
			if err := m.syncFile(srcChild, dstChild); err != nil {
				return err
			}
		}
	}

	return nil
}

func (m *Mirror) isRemotePath(p string) bool {
	return strings.HasPrefix(p, m.RemotePath)
}

func (m *Mirror) copyFile(srcFS, dstFS fs.ReadWriter, srcPath, dstPath string, mtime time.Time, mode os.FileMode) error {
	pr, pw := io.Pipe()
	errCh := make(chan error, 1)

	go func() {
		var err error
		if srcFS == m.Remote {
			err = srcFS.CopyTo(pw, srcPath)
		} else {
			data, readErr := srcFS.Read(srcPath)
			if readErr != nil {
				err = readErr
			} else {
				_, err = pw.Write(data)
			}
		}
		_ = pw.Close()
		errCh <- err
	}()

	var err error
	if dstFS == m.Remote {
		err = dstFS.CopyFrom(pr, dstPath, mtime, mode)
	} else {
		data, readErr := io.ReadAll(pr)
		if readErr != nil {
			err = readErr
		} else {
			err = dstFS.Write(dstPath, data, mtime, mode)
		}
	}

	copyErr := <-errCh
	if err != nil {
		return err
	}
	if copyErr != nil {
		return fmt.Errorf("failed to read source: %w", copyErr)
	}

	return nil
}
