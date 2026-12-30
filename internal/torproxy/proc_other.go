//go:build !windows

package torproxy

import "os/exec"

func applyProcAttrs(cmd *exec.Cmd) {}

func attachJob(cmd *exec.Cmd) any { return nil }

func killProcess(cmd *exec.Cmd, job any) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
