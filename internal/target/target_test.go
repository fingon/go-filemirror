package target

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantType TargetType
		wantUser string
		wantHost string
		wantPath string
		wantErr  bool
	}{
		{
			name:     "local relative path",
			input:    "somedir",
			wantType: TargetTypeLocal,
			wantPath: mustAbs(t, "somedir"),
		},
		{
			name:     "local absolute path",
			input:    "/etc",
			wantType: TargetTypeLocal,
			wantPath: "/etc",
		},
		{
			name:     "SSH user@host",
			input:    "user@host",
			wantType: TargetTypeSSH,
			wantUser: "user",
			wantHost: "host",
		},
		{
			name:     "SSH user@host: relative path",
			input:    "user@host:dir",
			wantType: TargetTypeSSH,
			wantUser: "user",
			wantHost: "host",
			wantPath: "dir",
			wantErr:  true,
		},
		{
			name:     "SSH user@host: absolute path",
			input:    "user@host:/etc",
			wantType: TargetTypeSSH,
			wantUser: "user",
			wantHost: "host",
			wantPath: "/etc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("Parse() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				return
			}
			if got.Type != tt.wantType {
				t.Errorf("Parse().Type = %v, want %v", got.Type, tt.wantType)
			}
			if got.User != tt.wantUser {
				t.Errorf("Parse().User = %v, want %v", got.User, tt.wantUser)
			}
			if got.Host != tt.wantHost {
				t.Errorf("Parse().Host = %v, want %v", got.Host, tt.wantHost)
			}
			if got.Path != "" && got.Path != tt.wantPath {
				if got.Type == TargetTypeLocal {
					if got.Path != tt.wantPath {
						t.Errorf("Parse().Path = %v, want %v", got.Path, tt.wantPath)
					}
				}
			}
			if got.RemotePath != tt.wantPath && tt.wantType == TargetTypeSSH {
				if got.RemotePath != tt.wantPath {
					t.Errorf("Parse().RemotePath = %v, want %v", got.RemotePath, tt.wantPath)
				}
			}
		})
	}
}

func mustAbs(t *testing.T, path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("Failed to get absolute path: %v", err)
	}
	return abs
}

func TestTargetString(t *testing.T) {
	tests := []struct {
		name     string
		target   Target
		expected string
	}{
		{
			name:     "local path",
			target:   Target{Type: TargetTypeLocal, Path: "/etc"},
			expected: "/etc",
		},
		{
			name:     "SSH host only",
			target:   Target{Type: TargetTypeSSH, User: "user", Host: "host"},
			expected: "user@host",
		},
		{
			name:     "SSH with absolute path",
			target:   Target{Type: TargetTypeSSH, User: "user", Host: "host", RemotePath: "/etc"},
			expected: "user@host:/etc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.target.String()
			if got != tt.expected {
				t.Errorf("String() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestTargetIsRemote(t *testing.T) {
	tests := []struct {
		name     string
		target   Target
		expected bool
	}{
		{
			name:     "local is not remote",
			target:   Target{Type: TargetTypeLocal},
			expected: false,
		},
		{
			name:     "SSH is remote",
			target:   Target{Type: TargetTypeSSH},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.target.IsRemote()
			if got != tt.expected {
				t.Errorf("IsRemote() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
