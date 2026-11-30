//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// detach puts the command in its own session.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
