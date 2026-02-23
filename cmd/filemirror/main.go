package main

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"

	"github.com/alecthomas/kong"
	"github.com/fingon/go-filemirror/internal/fs"
	"github.com/fingon/go-filemirror/internal/mirror"
	"github.com/fingon/go-filemirror/internal/target"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

var CLI struct {
	Target        string   `arg:"" name:"target" help:"Target (user@host, user@host:path, or local path)"`
	Files         []string `arg:"" name:"files" help:"Files to sync (supports @prefix for deletion, R: prefix for regexp)"`
	Bidirectional bool     `short:"b" long:"bidirectional" help:"Also sync remote to local if remote is newer"`
	Verbose       bool     `short:"v" long:"verbose" help:"Enable verbose logging"`
	DryRun        bool     `short:"n" long:"dry-run" help:"Show what would be done without doing it"`
	Jobs          int      `short:"j" long:"jobs" default:"0" help:"Number of parallel operations (default: number of CPU cores)"`
}

func main() {
	ctx := kong.Parse(&CLI)
	if err := ctx.Error; err != nil {
		slog.Error("error", "err", err)
		os.Exit(1)
	}

	if CLI.Verbose {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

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

	jobs := CLI.Jobs
	if jobs <= 0 {
		jobs = runtime.NumCPU()
	}

	if tgt.Type == target.TargetTypeLocal {
		m := mirror.NewMirror(localFS, localFS, localPath, tgt.Path, CLI.Bidirectional, CLI.Verbose, CLI.DryRun, jobs)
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

	m := mirror.NewMirror(localFS, remoteFS, localPath, remotePath, CLI.Bidirectional, CLI.Verbose, CLI.DryRun, jobs)
	return m.Sync(CLI.Files)
}

func connectToHost(user, host string) (*ssh.Client, error) {
	authMethods := []ssh.AuthMethod{}

	if agentAuth := authFromAgent(); agentAuth != nil {
		authMethods = append(authMethods, agentAuth)
	}

	if keyAuth := authFromKeyFiles(); keyAuth != nil {
		authMethods = append(authMethods, keyAuth)
	}

	if len(authMethods) == 0 {
		return nil, fmt.Errorf("no authentication methods available")
	}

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

func authFromAgent() ssh.AuthMethod {
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		slog.Debug("SSH_AUTH_SOCK not set")
		return nil
	}

	conn, err := net.Dial("unix", socket)
	if err != nil {
		slog.Debug("failed to dial SSH agent", "err", err)
		return nil
	}

	sshAgent := agent.NewClient(conn)
	signers, err := sshAgent.Signers()
	if err != nil {
		slog.Debug("failed to get signers from agent", "err", err)
		return nil
	}
	if len(signers) == 0 {
		slog.Debug("no signers available from agent")
		return nil
	}

	slog.Debug("agent auth configured", "keyCount", len(signers))
	return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		return signers, nil
	})
}

func authFromKeyFiles() ssh.AuthMethod {
	signers, err := loadDefaultKey()
	if err != nil {
		slog.Debug("key file auth not available", "err", err)
		return nil
	}
	slog.Debug("key file auth configured", "keyCount", len(signers))
	return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		return signers, nil
	})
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
