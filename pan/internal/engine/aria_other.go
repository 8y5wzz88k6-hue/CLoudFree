//go:build !windows

package engine

import "os/exec"

func ariaCommand(cmd *exec.Cmd) {}
