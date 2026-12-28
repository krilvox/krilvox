//go:build !windows

package engine

import (
	"errors"

	"krilvox/internal/model"
)

func (m *Manager) StartTunnel(kind model.EngineKind, tunnelName, configPath string) (*Handle, error) {
	return nil, errors.New("запуск туннелей доступен только в Windows")
}
func (m *Manager) StopTunnel(h *Handle) error { return nil }
func (m *Manager) Alive(h *Handle) bool       { return false }

func (m *Manager) CleanupOrphans() {}
