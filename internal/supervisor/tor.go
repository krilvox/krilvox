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
		if active || s.torTun != nil {
			s.stopTor("выключен")
		}
		return
	}
	want, r := s.torWanted()
	if !want {
		if active || s.torTun != nil {
			s.stopTor("остановлен: нет VPN с полным покрытием сети")
		}
		return
	}
	if !active {
		// Tor упал/остановился, а прозрачный TUN ещё мог остаться — убираем
		// его сразу, чтобы трафик не ушёл в никуда, затем перезапускаем Tor.
		if s.torTun != nil {
			s.stopTorTun()
		}
		if !s.torLastTry.IsZero() && time.Since(s.torLastTry) < 30*time.Second {
			return
		}
		s.torLastTry = time.Now()
		s.clearTorRelayRoutes()
		iface := r.IfIndex
		s.torRelayOn.Store(true)
		s.tor.SetRelayRoute(func(ip string) error {
			if !s.torRelayOn.Load() {
				return nil
			}
			return s.addTorRelayRoute(ip, iface)
		})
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
		return
	}
	if !ready {
		return
	}
	if !s.torReadyLogged {
		_, _, addr, _ := s.tor.Status()
		name := r.ProfileID
		if p, ok := s.findProfile(r.ProfileID); ok {
			name = p.Meta.Name
		}
		s.log("info", fmt.Sprintf("Tor SOCKS5 готов на %s через VPN «%s»", addr, name))
		s.torReadyLogged = true
	}
	if s.torTun == nil && !s.torTunBusy {
		if !s.torTunLastTry.IsZero() && time.Since(s.torTunLastTry) < 15*time.Second {
			return
		}
		s.torTunLastTry = time.Now()
		s.launchTorTun(r)
	}
}

func (s *Supervisor) stopTor(reason string) {
	active, _, _, _ := s.tor.Status()
	tun := s.torTun != nil
	s.torRelayOn.Store(false)
	s.stopTorTun()
	s.tor.Stop()
	s.clearTorRelayRoutes()
	s.torLastTry = time.Time{}
	s.torTunLastTry = time.Time{}
	s.torReadyLogged = false
	if (active || tun) && reason != "" {
		s.log("info", "Tor "+reason)
	}
}
