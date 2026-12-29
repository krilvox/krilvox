//go:build darwin

package supervisor

import (
	"context"
	"os/exec"
	"time"
)

func runPingCommand(host string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "ping", "-c", "1", "-W", "900", host).CombinedOutput()
}
