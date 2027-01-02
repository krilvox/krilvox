package supervisor

import (
	"context"
	"net"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"krilvox/internal/applog"
	"krilvox/internal/profiles"
)

// latencyTarget — адрес сервера профиля для измерения задержки.
type latencyTarget struct {
	id   string
	host string
	port int
	// icmp — для WireGuard/AmneziaWG: порт UDP, поэтому пробуем ICMP/хендшейк (с TCP-фолбэком).
	icmp bool
	// profile — исходный профиль для WG/AWG (нужен для пробного рукопожатия).
	profile *profiles.Loaded
	// busy — профиль подключён, подключается, отключается или ожидает
	// восстановления: пробное рукопожатие тем же ключом запрещено (оно
	// использует тот же ключ и может сорвать рукопожатие реального туннеля),
	// а кэш задержки сохраняем.
	busy bool
	// probe — состояние фоновой пробы для отмены при начале подключения.
	probe *wgProbeState
}

func (t latencyTarget) cancelled() bool {
	return t.probe != nil && t.probe.cancelled()
}

func latencyTargetFor(p *profiles.Loaded) (latencyTarget, bool) {
	d := profileDetails(p, 0)
	var host string
	port := 0
	useICMP := false
	if d.Xray != nil && d.Xray.Server != "" && d.Xray.Port > 0 {
		host, port = d.Xray.Server, d.Xray.Port
	} else if d.Peer != nil && d.Peer.Endpoint != "" {
		host, port = splitHostPortLenient(d.Peer.Endpoint)
		useICMP = true
	}
	if host == "" || port <= 0 {
		return latencyTarget{}, false
	}
	return latencyTarget{id: p.Meta.ID, host: host, port: port, icmp: useICMP, profile: p}, true
}

func (t latencyTarget) measure() int {
	if t.cancelled() {
		return 0
	}
	if t.icmp {
		if ms := probeICMP(t.host); ms > 0 {
			return ms
		}
		if t.cancelled() {
			return 0
		}
		if ms := probeSystemPing(t.host); ms > 0 {
			return ms
		}
		if t.cancelled() {
			return 0
		}
		if !t.busy && t.profile != nil {
			if ms := probeWGHandshake(t.profile, t.probe); ms > 0 {
				return ms
			}
		}
	}
	if t.cancelled() {
		return 0
	}
	return probeTCP(t.host, t.port)
}

// profileBusy сообщает, что профиль уже использует (или использует) свой
// WireGuard-ключ: проба-рукопожатие в это время недопустима.
func (s *Supervisor) profileBusy(id string) bool {
	if _, ok := s.running[id]; ok {
		return true
	}
	if s.connecting[id] || s.disconnecting[id] {
		return true
	}
	return s.connectedWant[id]
}

// beginWGProbe регистрирует фоновую пробу профиля (вызывается в цикле
// супервизора). nil — профиль занят или проба уже идёт.
func (s *Supervisor) beginWGProbe(id string) *wgProbeState {
	if s.profileBusy(id) {
		return nil
	}
	if _, ok := s.wgProbes[id]; ok {
		return nil
	}
	st := newWGProbeState()
	s.wgProbes[id] = st
	return st
}

// cancelWGProbe отменяет фоновую пробу профиля и, если проба уже запускала
// рукопожатие, ждёт её остановки. Вызывается в цикле супервизора перед
// запуском туннеля.
func (s *Supervisor) cancelWGProbe(id string, wait time.Duration) {
	st, ok := s.wgProbes[id]
	if !ok {
		return
	}
	st.cancelProbe()
	delete(s.wgProbes, id)
	if !st.handshakeStarted() {
		return
	}
	if wait <= 0 {
		wait = 2 * time.Second
	}
	select {
	case <-st.done:
	case <-time.After(wait):
	}
}

var pingTimeRe = regexp.MustCompile(`(?i)[=<]\s*(\d+)\s*(?:ms|мс)`)

// probeSystemPing — фолбэк через системный ping (работает без прав на raw-сокет
// и повторяет поведение обычного ping в Windows/Linux/macOS).
func probeSystemPing(host string) int {
	out, err := runPingCommand(host)
	if err != nil && len(out) == 0 {
		return 0
	}
	m := pingTimeRe.FindSubmatch(out)
	if len(m) < 2 {
		return 0
	}
	ms, err := strconv.Atoi(string(m[1]))
	if err != nil || ms <= 0 {
		return 0
	}
	return ms
}

// probeLatencies измеряет задержку до серверов профилей в фоне.
// Результат (мс, 0 — недоступен) сохраняется в s.latencies через цикл супервизора.
func (s *Supervisor) probeLatencies() {
	var targets []latencyTarget
	for _, p := range s.profiles {
		t, ok := latencyTargetFor(p)
		if !ok {
			continue
		}
		t.busy = s.profileBusy(p.Meta.ID)
		if t.icmp && t.profile != nil && !t.busy {
			if st := s.beginWGProbe(p.Meta.ID); st != nil {
				t.probe = st
			} else {
				t.busy = true
			}
		}
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		return
	}
	go func() {
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for _, t := range targets {
			wg.Add(1)
			sem <- struct{}{}
			go func(t latencyTarget) {
				defer func() { <-sem }()
				defer wg.Done()
				defer applog.RecoverPanic("latency.probe")
				ms := t.measure()
				if t.probe != nil {
					t.probe.finish()
				}
				cancelled := t.cancelled()
				s.do(func() {
					if t.probe != nil && s.wgProbes[t.id] == t.probe {
						delete(s.wgProbes, t.id)
					}
					if cancelled {
						return
					}
					if ms > 0 {
						s.latencies[t.id] = ms
					} else if !t.busy {
						delete(s.latencies, t.id)
					}
				})
			}(t)
		}
		wg.Wait()
		s.do(func() { s.refreshView() })
	}()
}

// Ping измеряет задержку до сервера профиля прямо сейчас и возвращает мс (0 — нет ответа).
func (s *Supervisor) Ping(id string) int {
	res := make(chan int, 1)
	s.do(func() {
		p, ok := s.findProfile(id)
		if !ok {
			res <- 0
			return
		}
		t, ok := latencyTargetFor(p)
		if !ok {
			res <- 0
			return
		}
		t.busy = s.profileBusy(id)
		var st *wgProbeState
		if t.icmp && t.profile != nil && !t.busy {
			if st = s.beginWGProbe(id); st != nil {
				t.probe = st
			} else {
				t.busy = true
			}
		}
		cached := s.latencies[id]
		go func() {
			defer applog.RecoverPanic("latency.ping")
			ms := t.measure()
			if st != nil {
				st.finish()
			}
			cancelled := st != nil && st.cancelled()
			if cancelled {
				ms = 0
			} else if ms <= 0 && t.busy && cached > 0 {
				ms = cached
			}
			s.do(func() {
				if st != nil && s.wgProbes[t.id] == st {
					delete(s.wgProbes, t.id)
				}
				if cancelled {
					return
				}
				if ms > 0 {
					s.latencies[t.id] = ms
				} else if !t.busy {
					delete(s.latencies, t.id)
				}
				s.refreshView()
			})
			res <- ms
		}()
	})
	select {
	case ms := <-res:
		return ms
	case <-time.After(3 * time.Second):
		return 0
	case <-s.stopCh:
		return 0
	}
}

func splitHostPortLenient(addr string) (string, int) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return "", 0
	}
	return host, port
}

func probeTCP(host string, port int) int {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 900*time.Millisecond)
	if err != nil {
		return 0
	}
	_ = conn.Close()
	ms := int(time.Since(start).Milliseconds())
	if ms < 1 {
		ms = 1
	}
	return ms
}

// probeICMP отправляет эхо-запрос (нужны права администратора на Windows).
func probeICMP(host string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	addrs, err := directResolver.LookupIPAddr(ctx, host)
	cancel()
	if err != nil {
		return 0
	}
	var v4, v6 net.IP
	for _, r := range addrs {
		ip := r.IP
		if ip4 := ip.To4(); ip4 != nil && v4 == nil {
			v4 = ip4
		}
		if ip.To4() == nil && ip.To16() != nil && v6 == nil {
			v6 = ip.To16()
		}
	}
	if v4 != nil {
		if ms := pingIP(v4, false); ms > 0 {
			return ms
		}
	}
	if v6 != nil {
		if ms := pingIP(v6, true); ms > 0 {
			return ms
		}
	}
	return 0
}

func pingIP(ip net.IP, isV6 bool) int {
	network, listen := "ip4:icmp", "0.0.0.0"
	proto := 1
	typ := icmp.Type(ipv4.ICMPTypeEcho)
	if isV6 {
		network, listen = "ip6:ipv6-icmp", "::"
		proto = 58
		typ = ipv6.ICMPTypeEchoRequest
	}
	conn, err := icmp.ListenPacket(network, listen)
	if err != nil {
		return 0
	}
	defer conn.Close()
	id := os.Getpid() & 0xffff
	msg := icmp.Message{
		Type: typ, Code: 0,
		Body: &icmp.Echo{ID: id, Seq: 1, Data: []byte("krilvox")},
	}
	wb, err := msg.Marshal(nil)
	if err != nil {
		return 0
	}
	deadline := time.Now().Add(900 * time.Millisecond)
	_ = conn.SetDeadline(deadline)
	start := time.Now()
	if _, err := conn.WriteTo(wb, &net.IPAddr{IP: ip}); err != nil {
		return 0
	}
	buf := make([]byte, 1500)
	for time.Now().Before(deadline) {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			return 0
		}
		rm, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil {
			continue
		}
		if rm.Type != ipv4.ICMPTypeEchoReply && rm.Type != ipv6.ICMPTypeEchoReply {
			continue
		}
		echo, ok := rm.Body.(*icmp.Echo)
		if !ok || echo.ID != id || echo.Seq != 1 {
			continue
		}
		ms := int(time.Since(start).Milliseconds())
		if ms < 1 {
			ms = 1
		}
		return ms
	}
	return 0
}
