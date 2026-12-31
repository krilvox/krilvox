package supervisor

import (
	"fmt"
	"time"
)

// torWanted сообщает, есть ли активный VPN с маршрутом по умолчанию через его
// интерфейс. Встроенный Tor запускается только в этом случае — его трафик
// обязан идти через VPN.
func (s *Supervisor) torWanted() (bool, *Running) {
	if s.plan.PrimaryV4 == "" {
		return false, nil
	}
	r := s.running[s.plan.PrimaryV4]
	if r == nil || r.IfIndex == 0 {
		return false, nil
	}
	if !s.lastSnapshot.HasRoute("0.0.0.0/0", r.IfIndex, "0.0.0.0") {
		return false, nil
	}
	return true, r
}

// syncTor приводит встроенный Tor в соответствие с настройкой и текущим
// планом маршрутов: запускает его только если пользователь включил Tor и
// активен VPN с полным покрытием сети, и гасит при отключении любого условия.
func (s *Supervisor) syncTor() {
	active, ready, _, _ := s.tor.Status()
	if !s.settings.TorEnabled {
		if active {
			s.stopTor("выключен")
		}
		return
	}
	want, r := s.torWanted()
	if !want {
		if active {
			s.stopTor("остановлен: нет VPN с полным покрытием сети")
		}
		return
	}
	if active {
		if ready && !s.torReadyLogged {
			_, _, addr, _ := s.tor.Status()
			name := r.ProfileID
			if p, ok := s.findProfile(r.ProfileID); ok {
				name = p.Meta.Name
			}
			s.log("info", fmt.Sprintf("Tor SOCKS5 готов на %s через VPN «%s»", addr, name))
			s.torReadyLogged = true
		}
		return
	}
	if !s.torLastTry.IsZero() && time.Since(s.torLastTry) < 30*time.Second {
		return
	}
	s.torLastTry = time.Now()
	if err := s.tor.Start(); err != nil {
		s.log("warn", "Tor: "+err.Error())
		return
	}
	s.torReadyLogged = false
	_, _, addr, _ := s.tor.Status()
	name := r.ProfileID
	if p, ok := s.findProfile(r.ProfileID); ok {
		name = p.Meta.Name
	}
	s.log("info", fmt.Sprintf("Tor запускается на %s через VPN «%s»", addr, name))
}

func (s *Supervisor) stopTor(reason string) {
	active, _, _, _ := s.tor.Status()
	s.tor.Stop()
	s.torLastTry = time.Time{}
	s.torReadyLogged = false
	if active && reason != "" {
		s.log("info", "Tor "+reason)
	}
}
