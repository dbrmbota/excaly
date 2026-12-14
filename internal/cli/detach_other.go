//go:build !unix

package cli

import "os/exec"

func configureDetach(child *exec.Cmd) {}
