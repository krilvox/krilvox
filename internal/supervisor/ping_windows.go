//go:build windows

package supervisor

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func runPingCommand(host string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ping", "-n", "1", "-w", "900", host)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.CombinedOutput()
}
