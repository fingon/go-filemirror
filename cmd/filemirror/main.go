package main

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"

	"github.com/alecthomas/kong"
	"github.com/fingon/go-filemirror/internal/fs"
	"github.com/fingon/go-filemirror/internal/mirror"
	"github.com/fingon/go-filemirror/internal/target"
	"golang.org/x/crypto/ssh"
)

var CLI struct {
	Target        string   `arg:"" name:"target" help:"Target (user@host, user@host:path, or local path)"`
	Files         []string `arg:"" name:"files" help:"Files to sync (supports @prefix for deletion, R: prefix for regexp)"`
	Bidirectional bool     `short:"b" long:"bidirectional" help:"Also sync remote to local if remote is newer"`
	Verbose       bool     `short:"v" long:"verbose" help:"Enable verbose logging"`
	DryRun        bool     `short:"n" long:"dry-run" help:"Show what would be done without doing it"`
}

func main() {
	_ = kong.Parse(&CLI)
	if err := run(); err != nil {
		slog.Error("error", "err", err)
		os.Exit(1)
	}
}

func run() error {
	tgt, err := target.Parse(CLI.Target)
	if err != nil {
		return fmt.Errorf("failed to parse target: %w", err)
	}

	localPath, err := filepath.Abs(".")
	if err != nil {
		return fmt.Errorf("failed to get current directory: %w", err)
	}

	localFS := fs.NewLocalFS()

	if tgt.Type == target.TargetTypeLocal {
		m := mirror.NewMirror(localFS, localFS, tgt.Path, tgt.Path, CLI.Bidirectional, CLI.Verbose, CLI.DryRun)
		return m.Sync(CLI.Files)
	}

	sshClient, err := connectToHost(tgt.User, tgt.Host)
	if err != nil {
		return fmt.Errorf("failed to connect to %s@%s: %w", tgt.User, tgt.Host, err)
	}
	defer func() { _ = sshClient.Close() }()

	remoteFS, err := fs.NewRemoteFS(sshClient)
	if err != nil {
		_ = sshClient.Close()
		return fmt.Errorf("failed to create remote fs: %w", err)
	}
	defer func() { _ = remoteFS.Close() }()

	remotePath := tgt.RemotePath
	if remotePath == "" {
		remotePath = "."
	}

	m := mirror.NewMirror(localFS, remoteFS, localPath, remotePath, CLI.Bidirectional, CLI.Verbose, CLI.DryRun)
	return m.Sync(CLI.Files)
}

func connectToHost(user, host string) (*ssh.Client, error) {
	authMethods := []ssh.AuthMethod{}

	authMethods = append(authMethods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		return loadDefaultKey()
	}))

	config := &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	client, err := ssh.Dial("tcp", net.JoinHostPort(host, "22"), config)
	if err != nil {
		return nil, fmt.Errorf("failed to dial %s: %w", host, err)
	}

	return client, nil
}

func loadDefaultKey() ([]ssh.Signer, error) {
	homeDir := os.Getenv("HOME")
	if homeDir == "" {
		return nil, fmt.Errorf("HOME not set")
	}

	keyPaths := []string{
		filepath.Join(homeDir, ".ssh", "id_ed25519"),
		filepath.Join(homeDir, ".ssh", "id_rsa"),
		filepath.Join(homeDir, ".ssh", "id_ecdsa"),
	}

	for _, keyPath := range keyPaths {
		if _, err := os.Stat(keyPath); err == nil {
			key, err := os.ReadFile(keyPath)
			if err != nil {
				continue
			}

			signer, err := ssh.ParsePrivateKey(key)
			if err != nil {
				continue
			}

			return []ssh.Signer{signer}, nil
		}
	}

	return nil, fmt.Errorf("no SSH key found")
}
