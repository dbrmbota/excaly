//go:build !unix

package headless

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func setProcessGroup(cmd *exec.Cmd) {}

func processGroupAlive(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false, nil
	}
	_ = proc
	return true, nil
}

func signalProcessGroupTERM(pid int) (bool, error) {
	return signalProcessGroupKILL(pid)
}

func signalProcessGroupKILL(pid int) (bool, error) {
	if pid <= 0 {
		return true, nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return true, nil
	}
	err = proc.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("kill browser process: %w", err)
	}
	return false, nil
}

func isPermErr(error) bool {
	return false
}
