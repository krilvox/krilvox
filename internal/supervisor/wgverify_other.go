//go:build !windows

package supervisor

import "krilvox/internal/profiles"

// verifyWGHandshakeResult на не-Windows платформах недоступна: туннели там
// не запускаются, проверка не требуется.
func (s *Supervisor) verifyWGHandshakeResult(*profiles.Loaded, string) (int, error) { return 0, nil }
