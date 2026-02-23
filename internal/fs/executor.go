package fs

import (
	"bytes"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
)

type Session interface {
	Run(cmd string) error
	Output(cmd string) ([]byte, error)
	CombinedOutput(cmd string) ([]byte, error)
	StdinPipe() (io.WriteCloser, error)
	Wait() error
	Close() error
}

type sshSession struct {
	*ssh.Session
}

func (s *sshSession) Output(cmd string) ([]byte, error) {
	return s.Session.Output(cmd)
}

func (s *sshSession) CombinedOutput(cmd string) ([]byte, error) {
	return s.Session.CombinedOutput(cmd)
}

type FakeResponse struct {
	Output []byte
	Err    error
}

type FakeSession struct {
	Commands  []string
	Responses map[string]*FakeResponse
	StdinData map[string][]byte

	currentCmd   string
	currentStdin *bytes.Buffer
	stdinWriter  *fakeStdinWriter
	waitCalled   bool
	closed       bool
}

func NewFakeSession() *FakeSession {
	return &FakeSession{
		Responses: make(map[string]*FakeResponse),
		StdinData: make(map[string][]byte),
	}
}

func (f *FakeSession) SetResponse(key string, resp *FakeResponse) {
	f.Responses[key] = resp
}

func (f *FakeSession) addCommand(cmd string) {
	f.Commands = append(f.Commands, cmd)
}

func (f *FakeSession) getResponse(cmd string) *FakeResponse {
	// Try exact match first
	if resp, ok := f.Responses[cmd]; ok {
		return resp
	}
	// Try prefix match (first word)
	parts := strings.Fields(cmd)
	if len(parts) > 0 {
		if resp, ok := f.Responses[parts[0]]; ok {
			return resp
		}
	}
	return nil
}

func (f *FakeSession) Run(cmd string) error {
	f.addCommand(cmd)
	resp := f.getResponse(cmd)
	if resp == nil {
		return nil
	}
	return resp.Err
}

func (f *FakeSession) Output(cmd string) ([]byte, error) {
	f.addCommand(cmd)
	resp := f.getResponse(cmd)
	if resp == nil {
		return nil, nil
	}
	return resp.Output, resp.Err
}

func (f *FakeSession) CombinedOutput(cmd string) ([]byte, error) {
	f.addCommand(cmd)
	resp := f.getResponse(cmd)
	if resp == nil {
		return nil, nil
	}
	return resp.Output, resp.Err
}

func (f *FakeSession) StdinPipe() (io.WriteCloser, error) {
	f.currentStdin = &bytes.Buffer{}
	f.currentCmd = ""
	f.stdinWriter = &fakeStdinWriter{buf: f.currentStdin, session: f}
	return f.stdinWriter, nil
}

func (f *FakeSession) Wait() error {
	f.waitCalled = true
	if f.currentStdin != nil && f.currentCmd != "" {
		f.StdinData[f.currentCmd] = f.currentStdin.Bytes()
	}
	return nil
}

func (f *FakeSession) Close() error {
	f.closed = true
	return nil
}

type fakeStdinWriter struct {
	buf     *bytes.Buffer
	session *FakeSession
	cmd     string
}

func (f *fakeStdinWriter) Write(p []byte) (int, error) {
	return f.buf.Write(p)
}

func (f *fakeStdinWriter) Close() error {
	if f.session != nil && f.cmd != "" {
		f.session.StdinData[f.cmd] = f.buf.Bytes()
	}
	return nil
}
