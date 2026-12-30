//go:build !windows

package supervisor

import "errors"

func startHiddenPowerShell(string) error {
	return errors.New("запуск установщика доступен только в Windows")
}
