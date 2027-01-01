//go:build unix

package tools

import (
	"os/exec"
	"syscall"
)

// Cancel pipelines along with the shell, not just the immediate child.
func configureCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
