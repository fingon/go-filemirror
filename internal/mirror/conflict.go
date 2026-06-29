package mirror

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const (
	conflictPrompt        = "Propagate remote changes to local source? [y/N] "
	conflictPromptTimeout = 10 * time.Second
)

type TerminalConflictHandler struct {
	input  *os.File
	output *os.File
}

func NewTerminalConflictHandler(input, output *os.File) *TerminalConflictHandler {
	return &TerminalConflictHandler{
		input:  input,
		output: output,
	}
}

func (h *TerminalConflictHandler) CanPrompt() bool {
	if h.input == nil || h.output == nil {
		return false
	}
	return term.IsTerminal(int(h.input.Fd())) && term.IsTerminal(int(h.output.Fd()))
}

func (h *TerminalConflictHandler) ConfirmPropagation(conflict RemoteConflict) (bool, error) {
	if _, err := fmt.Fprint(h.output, conflict.Diff); err != nil {
		return false, fmt.Errorf("failed to write diff: %w", err)
	}
	if _, err := fmt.Fprint(h.output, conflictPrompt); err != nil {
		return false, fmt.Errorf("failed to write prompt: %w", err)
	}

	answer, err := h.readAnswer()
	if err != nil {
		return false, err
	}
	if _, err := fmt.Fprintln(h.output); err != nil {
		return false, fmt.Errorf("failed to finish prompt line: %w", err)
	}
	return answer == 'y' || answer == 'Y', nil
}

func (h *TerminalConflictHandler) readAnswer() (answer byte, err error) {
	fd := int(h.input.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return 0, fmt.Errorf("failed to set terminal raw mode: %w", err)
	}
	defer func() {
		restoreErr := term.Restore(fd, oldState)
		if restoreErr != nil && err == nil {
			err = fmt.Errorf("failed to restore terminal mode: %w", restoreErr)
		}
	}()

	deadline := time.Now().Add(conflictPromptTimeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, nil
		}

		var readSet unix.FdSet
		readSet.Set(fd)
		timeout := unix.NsecToTimeval(remaining.Nanoseconds())
		ready, err := unix.Select(fd+1, &readSet, nil, nil, &timeout)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return 0, fmt.Errorf("failed to wait for prompt answer: %w", err)
		}
		if ready == 0 {
			return 0, nil
		}

		buf := []byte{0}
		if _, err := h.input.Read(buf); err != nil {
			return 0, fmt.Errorf("failed to read prompt answer: %w", err)
		}
		return buf[0], nil
	}
}
