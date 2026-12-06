//go:build !unix

package browser

import "os/exec"

func detachProcess(cmd *exec.Cmd) {}
