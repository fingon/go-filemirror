package fs

import (
	"fmt"

	"golang.org/x/crypto/ssh"
)

func NewRemoteFS(client *ssh.Client) (ReadWriter, error) {
	sftpFS, err := NewSFTPFS(client)
	if err == nil {
		return sftpFS, nil
	}

	shellFS, err := NewShellFS(client)
	if err != nil {
		return nil, fmt.Errorf("failed to create shell fs: %w", err)
	}

	return shellFS, nil
}
