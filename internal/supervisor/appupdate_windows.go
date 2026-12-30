//go:build windows

package supervisor

import (
	"os/exec"
	"syscall"
)

// startHiddenPowerShell запускает PowerShell без окна консоли.
func startHiddenPowerShell(script string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}
