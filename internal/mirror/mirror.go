package mirror

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/fingon/go-filemirror/internal/fs"
)

type Mirror struct {
	Local         fs.ReadWriter
	Remote        fs.ReadWriter
	LocalPath     string
	RemotePath    string
	Bidirectional bool
	Verbose       bool
	DryRun        bool
	logger        *slog.Logger
}

func NewMirror(local, remote fs.ReadWriter, localPath, remotePath string, bidirectional, verbose, dryRun bool) *Mirror {
	return &Mirror{
		Local:         local,
		Remote:        remote,
		LocalPath:     localPath,
		RemotePath:    remotePath,
		Bidirectional: bidirectional,
		Verbose:       verbose,
		DryRun:        dryRun,
		logger:        slog.Default(),
	}
}

func (m *Mirror) logf(format string, args ...interface{}) {
	if m.Verbose {
		m.logger.Info(fmt.Sprintf(format, args...))
	}
}

func (m *Mirror) Sync(files []string) error {
	expandedFiles, err := m.ExpandFiles(files)
	if err != nil {
		return fmt.Errorf("failed to expand files: %w", err)
	}

	for _, file := range expandedFiles {
		if strings.HasPrefix(file, "@") {
			remotePath := m.Remote.Join(m.RemotePath, file[1:])
			if m.DryRun {
				m.logf("Would remove %s", remotePath)
			} else {
				if err := m.Remote.Remove(remotePath); err != nil {
					m.logf("Failed to remove %s: %v", remotePath, err)
				} else {
					m.logf("Removed %s", remotePath)
				}
			}
			continue
		}

		localPath := m.Local.Join(m.LocalPath, file)
		remotePath := m.Remote.Join(m.RemotePath, file)

		if err := m.syncFile(localPath, remotePath); err != nil {
			return err
		}

		if m.Bidirectional {
			if err := m.syncFile(remotePath, localPath); err != nil {
				return err
			}
		}
	}

	return nil
}

func (m *Mirror) ExpandFiles(files []string) ([]string, error) {
	var result []string

	for _, f := range files {
		if strings.HasPrefix(f, "R:") {
			pattern := f[2:]
			re, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("invalid regexp %q: %w", pattern, err)
			}

			entries, err := m.Local.ReadDir(m.LocalPath)
			if err != nil {
				return nil, fmt.Errorf("failed to read local directory: %w", err)
			}

			for _, e := range entries {
				if re.MatchString(e.Name) {
					result = append(result, e.Name)
				}
			}
		} else {
			result = append(result, f)
		}
	}

	return result, nil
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
			m.logf("Failed to stat %s: %v", dstPathForStat, err)
		}
	}

	if dstInfo != nil && !srcInfo.ModTime.After(dstInfo.ModTime) {
		if m.Verbose {
			m.logf("%s is not newer than %s, skipping", srcPath, dstPath)
		}
		return nil
	}

	if m.DryRun {
		m.logf("Would copy %s -> %s", srcPath, dstPath)
		return nil
	}

	if err := m.copyFile(srcFS, dstFS, srcPath, dstPath, srcInfo.ModTime); err != nil {
		return fmt.Errorf("failed to copy %s -> %s: %w", srcPath, dstPath, err)
	}

	m.logf("Copied %s -> %s", srcPath, dstPath)
	return nil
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

func (m *Mirror) copyFile(srcFS, dstFS fs.ReadWriter, srcPath, dstPath string, mtime time.Time) error {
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
		err = dstFS.CopyFrom(pr, dstPath, mtime)
	} else {
		data, readErr := io.ReadAll(pr)
		if readErr != nil {
			err = readErr
		} else {
			err = dstFS.Write(dstPath, data, mtime)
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
