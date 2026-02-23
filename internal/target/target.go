package target

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type TargetType int

const (
	TargetTypeLocal TargetType = iota
	TargetTypeSSH
)

type Target struct {
	Type       TargetType
	User       string
	Host       string
	Path       string
	RemotePath string
}

func (t Target) String() string {
	switch t.Type {
	case TargetTypeLocal:
		return t.Path
	case TargetTypeSSH:
		result := t.Host
		if t.User != "" {
			result = t.User + "@" + result
		}
		if t.RemotePath != "" {
			result += ":" + t.RemotePath
		}
		return result
	default:
		return ""
	}
}

func (t Target) IsRemote() bool {
	return t.Type == TargetTypeSSH
}

func Parse(target string) (*Target, error) {
	atIndex := strings.Index(target, "@")
	colonIndex := strings.Index(target, ":")

	if atIndex == -1 {
		abs, err := filepath.Abs(target)
		if err != nil {
			return nil, fmt.Errorf("failed to get absolute path: %w", err)
		}
		return &Target{
			Type: TargetTypeLocal,
			Path: abs,
		}, nil
	}

	if colonIndex == -1 {
		user := target[:atIndex]
		host := target[atIndex+1:]
		if user == "" {
			user = os.Getenv("USER")
			if user == "" {
				return nil, fmt.Errorf("no user specified in %q and USER env not set", target)
			}
		}
		return &Target{
			Type:       TargetTypeSSH,
			User:       user,
			Host:       host,
			RemotePath: "",
		}, nil
	}

	if colonIndex > atIndex {
		user := target[:atIndex]
		rest := target[atIndex+1:]
		colonIdx := strings.Index(rest, ":")
		host := rest[:colonIdx]
		remotePath := ""
		if colonIdx != -1 && colonIdx < len(rest) {
			remotePath = rest[colonIdx+1:]
			if !strings.HasPrefix(remotePath, "/") {
				return nil, fmt.Errorf("remote path must be absolute when specified with host")
			}
		}
		return &Target{
			Type:       TargetTypeSSH,
			User:       user,
			Host:       host,
			RemotePath: remotePath,
		}, nil
	}

	return nil, fmt.Errorf("invalid target format: %s", target)
}
