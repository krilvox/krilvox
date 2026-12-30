//go:build !windows

package platform

import (
	"errors"
	"fmt"
	"net/netip"

	"krilvox/internal/model"
)

func IsSupported() bool { return false }
func IsAdmin() bool     { return false }

func Snapshot() (NetSnapshot, error) {
	return NetSnapshot{}, errors.New("сетевые функции доступны только в Windows")
}
func RunNetOps(ops []NetOp) error                         { return ErrorUnsupported() }
func KillSwitchRemoveRules() error                        { return ErrorUnsupported() }
func KillSwitchInstallRules([]netip.Addr, []string) error { return ErrorUnsupported() }
func TorInstallRules(string, []string) error              { return ErrorUnsupported() }
func TorRemoveRules() error                               { return ErrorUnsupported() }
func RestoreDefaults([]RemovedDefault) error              { return ErrorUnsupported() }
func CleanupStale(*KillSwitchState) error                 { return nil }
func ProbeWSL() model.WslStatus {
	return model.WslStatus{Note: "WSL доступен только в Windows"}
}

// SetAutoStart на не-Windows ничего не меняет (автозапуск реализован для Windows).
func SetAutoStart(enabled bool) error {
	if enabled {
		return fmt.Errorf("автозапуск доступен только в Windows")
	}
	return nil
}
