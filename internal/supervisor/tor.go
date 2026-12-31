package supervisor

import (
	"fmt"
	"strings"
	"time"

	"krilvox/internal/platform"
	"krilvox/internal/torproxy"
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

func physicalAliasList(snap platform.NetSnapshot) []string {
	adapters := snap.PhysicalAdapters(nil)
	out := make([]string, 0, len(adapters))
	for _, a := range adapters {
		out = append(out, a.Alias)
	}
	return out
}

// syncTor приводит встроенный Tor в соответствие с текущим планом маршрутов:
// поднимает SOCKS5 при VPN с полным покрытием сети и гасит его, когда такого
// VPN нет. Правила firewall запрещают tor.exe ходить через физические
// адаптеры, поэтому трафик Tor возможен только через VPN-интерфейс.
func (s *Supervisor) syncTor() {
	want, r := s.torWanted()
	active, _, _ := s.tor.Status()
	if !want {
		if active {
			s.stopTor("остановлен: нет VPN с полным покрытием сети")
		} else if s.torRulesKey != "" {
			_ = platform.TorRemoveRules()
			s.torRulesKey = ""
		}
		return
	}
	aliases := physicalAliasList(s.lastSnapshot)
	key := strings.Join(aliases, "|")
	if active {
		if key != s.torRulesKey {
			if bin := torproxy.FindBinary(s.paths); bin != "" {
				if err := platform.TorInstallRules(bin, aliases); err == nil {
					s.torRulesKey = key
				}
			}
		}
		return
	}
	if !s.torLastTry.IsZero() && time.Since(s.torLastTry) < 30*time.Second {
		return
	}
	s.torLastTry = time.Now()
	bin := torproxy.FindBinary(s.paths)
	if bin != "" {
		if err := platform.TorInstallRules(bin, aliases); err != nil {
			s.log("warn", "Tor: правила firewall: "+err.Error())
			s.torRulesKey = ""
		} else {
			s.torRulesKey = key
		}
	}
	if err := s.tor.Start(); err != nil {
		_ = platform.TorRemoveRules()
		s.torRulesKey = ""
		s.log("warn", "Tor: "+err.Error())
		return
	}
	name := r.ProfileID
	if p, ok := s.findProfile(r.ProfileID); ok {
		name = p.Meta.Name
	}
	_, addr, _ := s.tor.Status()
	if addr == "" {
		addr = torproxy.ListenAddr
	}
	s.log("info", fmt.Sprintf("Tor SOCKS5 запущен на %s через VPN «%s»", addr, name))
}

func (s *Supervisor) stopTor(reason string) {
	s.tor.Stop()
	_ = platform.TorRemoveRules()
	s.torRulesKey = ""
	s.torLastTry = time.Time{}
	if reason != "" {
		s.log("info", "Tor "+reason)
	}
}
