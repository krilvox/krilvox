//go:build !windows

package supervisor

import "krilvox/internal/profiles"

// verifyWGHandshake на не-Windows платформах недоступна: туннели там не
// запускаются, проверка не требуется.
func (s *Supervisor) verifyWGHandshake(*profiles.Loaded, string) error { return nil }
