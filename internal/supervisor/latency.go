package supervisor

import (
	"net"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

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
	// connected — профиль сейчас подключён: пробное рукопожатие тем же
	// ключом увело бы сессию сервера на пробный сокет и оборвало туннель.
	connected bool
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
	if t.icmp {
		if ms := probeICMP(t.host); ms > 0 {
			return ms
		}
		if ms := probeSystemPing(t.host); ms > 0 {
			return ms
		}
		if !t.connected && t.profile != nil {
			if ms := probeWGHandshake(t.profile); ms > 0 {
				return ms
			}
		}
	}
	return probeTCP(t.host, t.port)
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
		if t, ok := latencyTargetFor(p); ok {
			_, t.connected = s.running[p.Meta.ID]
			targets = append(targets, t)
		}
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
				defer wg.Done()
				defer func() { <-sem }()
				ms := t.measure()
				s.do(func() {
					if ms > 0 {
						s.latencies[t.id] = ms
					} else if !t.connected {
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
		_, t.connected = s.running[id]
		cached := s.latencies[id]
		go func() {
			ms := t.measure()
			if ms <= 0 && t.connected && cached > 0 {
				ms = cached
			}
			s.do(func() {
				if ms > 0 {
					s.latencies[t.id] = ms
				} else if !t.connected {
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
	ips, err := net.LookupIP(host)
	if err != nil {
		return 0
	}
	var v4, v6 net.IP
	for _, ip := range ips {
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
