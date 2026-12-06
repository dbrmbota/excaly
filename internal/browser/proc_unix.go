//go:build unix

package browser

import (
	"os/exec"
	"syscall"
)

// Setpgid keeps the browser out of excaly's terminal process group, so Ctrl+C does not reach it.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
