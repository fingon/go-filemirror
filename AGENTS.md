# AGENTS.md - Go FileMirror Development Guide

This document provides guidelines for agentic coding agents working on this repository.

## Project Overview

Go FileMirror is a tool for keeping configuration files in sync between local and remote hosts. It copies local files to remote ones if they are more recent.

## Build, Lint, and Test Commands

### Linting
```bash
# Run full linting suite which also fixes formatting
make lint

# Run on specific files
go tool golangci-lint run path/to/file.go
```

### Running Tests
```bash
# Run all tests
go test ./...
```

### Building
```bash
# Build the binary
go build -o filemirror ./cmd/...
```

### Pre-commit Hooks
```bash
# Install pre-commit hooks
pre-commit install

# Run pre-commit manually
pre-commit run --all-files
```

## Code Style Guidelines

### General Principles

- Write clean, readable, idiomatic Go code
- Follow the [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments) style guide
- Keep functions short and focused (single responsibility)
- Use meaningful variable and function names

### Imports

- Use the standard Go import organization:
  1. Standard library packages
  2. Third-party packages
  3. Internal packages
  
- Use blank imports (`_`) only when necessary for side effects
- Use dot imports (`.`) only in test files (`_test.go`)

### Error Handling

- Always handle errors explicitly; never ignore them with `_`
- Return meaningful errors with context using `fmt.Errorf` or `errors.Wrap`
- Use sentinel errors for expected error conditions
- Check errors early and return early (fail fast)
- Avoid generic error messages; be specific

Example:
```go
// Good: Contextual error
if err != nil {
    return fmt.Errorf("failed to open config file %s: %w", path, err)
}

// Good: Sentinel error
var ErrHostUnreachable = errors.New("host unreachable")

// Bad: Ignoring error
data, _ := os.ReadFile(path)
```

### Logging

- Use structured logging with appropriate levels (debug, info, warn, error)
- Include relevant context in log messages
- Use `log/slog` from standard library
- Avoid logging sensitive information (passwords, tokens, keys)

### Testing

- Write tests in `*_test.go` files in the same package
- Use table-driven tests for multiple test cases
- Use descriptive test names: `TestFunctionName_Scenario_ExpectedResult`
- Use `t.Helper()` for test helper functions
- Use `gotest.tools/v3` ( golden file handling. assert )

### Configuration

- Use `github.com/alecthomas/kong` for CLI argument parsing
- Provide sensible defaults with environment variable overrides where appropriate
- Validate configuration at startup

### Documentation

- Do not write code comments, unless it is something not obvious from the code - document behavior, not implementation

## Project Structure

Recommended structure:
```
go-filemirror/
├── cmd/
│   └── filemirror/
│       └── main.go
├── internal/
│   ├── config/
│   ├── mirror/
│   └── util/
├── pkg/
│   └── (reusable packages)
├── go.mod
├── go.sum
├── Makefile
└── AGENTS.md
```

## Git Conventions

- Use meaningful commit messages
- Keep commits atomic and focused
- Run `make lint` and tests before committing

## Key Dependencies

- `github.com/alecthomas/kong` - CLI argument parsing
- `golangci/golangci-lint` - Linting (configured in Makefile)
- `gotest.tools/v3` - Testing infrastructure
