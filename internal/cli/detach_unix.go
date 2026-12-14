//go:build unix

package cli

import (
	"os/exec"
	"syscall"
)

func configureDetach(child *exec.Cmd) {
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
