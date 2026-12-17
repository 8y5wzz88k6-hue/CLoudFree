package engine

import (
	"os/exec"
	"syscall"
)

func ariaCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
