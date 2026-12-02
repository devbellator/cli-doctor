//go:build unix

package doctor

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func setScanProcessGroup(cmd *exec.Cmd) {
	// Maven wrappers and Cargo start children that can outlive the launcher and hold its output pipes open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
