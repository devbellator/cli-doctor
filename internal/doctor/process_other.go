//go:build !unix

package doctor

import "os/exec"

func setScanProcessGroup(cmd *exec.Cmd) {}
