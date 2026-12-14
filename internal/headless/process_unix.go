//go:build unix

package headless

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func processGroupAlive(pid int) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	err := syscall.Kill(-pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check browser process group: %w", err)
	}
	return true, nil
}

func signalProcessGroupTERM(pid int) (bool, error) {
	return signalProcessGroup(pid, syscall.SIGTERM, "SIGTERM")
}

func signalProcessGroupKILL(pid int) (bool, error) {
	return signalProcessGroup(pid, syscall.SIGKILL, "SIGKILL")
}

func isPermErr(err error) bool {
	return errors.Is(err, syscall.EPERM)
}

func signalProcessGroup(pid int, sig syscall.Signal, label string) (bool, error) {
	if pid <= 0 {
		return true, nil
	}
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("signal browser process group (%s): %w", label, err)
	}
	return false, nil
}
