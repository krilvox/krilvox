package supervisor

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/tuntest"

	"krilvox/internal/profiles"
	"krilvox/internal/wgcfg"
)

// wgProbeState управляет одной фоновой пробой рукопожатия профиля: позволяет
// отменить пробу при начале подключения и дождаться её реального завершения,
// чтобы проба и туннель никогда не использовали один ключ одновременно.
type wgProbeState struct {
	mu         sync.Mutex
	cancel     chan struct{}
	done       chan struct{}
	started    bool
	stopped    bool
	cancelOnce sync.Once
	doneOnce   sync.Once
}

func newWGProbeState() *wgProbeState {
	return &wgProbeState{
		cancel: make(chan struct{}),
		done:   make(chan struct{}),
	}
}

// beginHandshake разрешает пробное рукопожатие, если проба не отменена.
func (s *wgProbeState) beginHandshake() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.started = true
	return true
}

// cancelProbe отменяет пробу: новые рукопожатия не начнутся, текущее
// прервётся при ближайшей проверке отмены.
func (s *wgProbeState) cancelProbe() {
	s.mu.Lock()
	s.stopped = true
	s.cancelOnce.Do(func() { close(s.cancel) })
	s.mu.Unlock()
}

func (s *wgProbeState) cancelled() bool {
	select {
	case <-s.cancel:
		return true
	default:
		return false
	}
}

func (s *wgProbeState) handshakeStarted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

func (s *wgProbeState) finish() {
	s.doneOnce.Do(func() { close(s.done) })
}

// probeWGHandshake измеряет задержку до WG/AWG-сервера настоящим рукопожатием
// WireGuard через amneziawg-go. Работает, даже если сервер блокирует ICMP и TCP
// (обычная ситуация для UDP-порта WireGuard). st может быть nil (без отмены).
func probeWGHandshake(p *profiles.Loaded, st *wgProbeState) int {
	if p == nil || p.WG == nil {
		return 0
	}
	if st != nil && st.cancelled() {
		return 0
	}
	cfg := p.WG
	peer, endpoint, err := probePeerEndpoint(cfg)
	if err != nil {
		return 0
	}
	// Две попытки: первая может потеряться, если сеть ещё поднимается.
	for attempt := 0; attempt < 2; attempt++ {
		if st != nil && st.cancelled() {
			return 0
		}
		if ms := probeWGHandshakeOnce(cfg, peer, endpoint, st); ms > 0 {
			return ms
		}
		if st != nil {
			select {
			case <-time.After(150 * time.Millisecond):
			case <-st.cancel:
				return 0
			}
		} else {
			time.Sleep(150 * time.Millisecond)
		}
		if st != nil && st.cancelled() {
			return 0
		}
	}
	return 0
}

func probePeerEndpoint(cfg *wgcfg.Config) (*wgcfg.Peer, string, error) {
	for i := range cfg.Peers {
		peer := &cfg.Peers[i]
		if peer.Endpoint == nil || peer.Endpoint.Host == "" || peer.PublicKey == "" {
			continue
		}
		host := peer.Endpoint.Host
		if ip, err := netip.ParseAddr(host); err != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
			addrs, lerr := net.DefaultResolver.LookupIP(ctx, "ip", host)
			cancel()
			if lerr != nil || len(addrs) == 0 {
				continue
			}
			var chosen net.IP
			for _, a := range addrs {
				if v4 := a.To4(); v4 != nil {
					chosen = v4
					break
				}
				if chosen == nil {
					chosen = a
				}
			}
			if chosen == nil {
				continue
			}
			host = chosen.String()
		} else {
			host = ip.Unmap().String()
		}
		return peer, net.JoinHostPort(host, strconv.Itoa(int(peer.Endpoint.Port))), nil
	}
	return nil, "", errors.New("нет пира с Endpoint")
}

func probeWGHandshakeOnce(cfg *wgcfg.Config, peer *wgcfg.Peer, endpoint string, st *wgProbeState) int {
	if st != nil && st.cancelled() {
		return 0
	}
	privHex, err := wgKeyHex(cfg.Interface.PrivateKey)
	if err != nil {
		return 0
	}
	pubHex, err := wgKeyHex(peer.PublicKey)
	if err != nil {
		return 0
	}
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\n", privHex)
	b.WriteString("replace_peers=true\n")
	fmt.Fprintf(&b, "public_key=%s\n", pubHex)
	if peer.PresharedKey != "" {
		if psk, err := wgKeyHex(peer.PresharedKey); err == nil {
			fmt.Fprintf(&b, "preshared_key=%s\n", psk)
		}
	}
	fmt.Fprintf(&b, "endpoint=%s\n", endpoint)
	b.WriteString("allowed_ip=0.0.0.0/0\n")
	b.WriteString("allowed_ip=::/0\n")
	b.WriteString("persistent_keepalive_interval=25\n")
	writeAWGParams(&b, cfg.Interface.AWG)

	if st != nil && !st.beginHandshake() {
		return 0
	}
	tunDev := newProbeTUN()
	dev := device.NewDevice(tunDev, conn.NewStdNetBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer dev.Close()
	if err := dev.IpcSet(b.String()); err != nil {
		return 0
	}
	if err := dev.Up(); err != nil {
		return 0
	}
	src := netip.MustParseAddr("10.0.0.2")
	for _, a := range cfg.Interface.Addresses {
		if a.Addr().Is4() && !a.Addr().IsUnspecified() {
			src = a.Addr()
			break
		}
	}
	start := time.Now()
	tunDev.inject(tuntest.Ping(netip.MustParseAddr("1.1.1.1"), src))
	deadline := start.Add(1600 * time.Millisecond)
	for time.Now().Before(deadline) {
		if st != nil && st.cancelled() {
			return 0
		}
		if state, err := dev.IpcGet(); err == nil && handshakeCompleted(state) {
			ms := int(time.Since(start).Milliseconds())
			if ms < 1 {
				ms = 1
			}
			return ms
		}
		time.Sleep(5 * time.Millisecond)
	}
	return 0
}

func wgKeyHex(b64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", err
	}
	if len(raw) != 32 {
		return "", errors.New("неверная длина ключа")
	}
	return hex.EncodeToString(raw), nil
}

func handshakeCompleted(uapi string) bool {
	for _, line := range strings.Split(uapi, "\n") {
		if strings.HasPrefix(line, "last_handshake_time_sec=") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "last_handshake_time_sec="))
			if v != "" && v != "0" {
				return true
			}
		}
	}
	return false
}

func writeAWGParams(b *strings.Builder, a wgcfg.AwgParams) {
	u := func(key string, p *uint16) {
		if p != nil {
			fmt.Fprintf(b, "%s=%d\n", key, *p)
		}
	}
	u("jc", a.Jc)
	u("jmin", a.Jmin)
	u("jmax", a.Jmax)
	u("s1", a.S1)
	u("s2", a.S2)
	u("s3", a.S3)
	u("s4", a.S4)
	for i, v := range []string{a.H1, a.H2, a.H3, a.H4} {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(b, "h%d=%s\n", i+1, v)
		}
	}
	for i := 1; i <= 5; i++ {
		if strings.TrimSpace(a.IPackets[i]) != "" {
			fmt.Fprintf(b, "i%d=%s\n", i, a.IPackets[i])
		}
	}
	extraKeys := map[string]string{
		"HeaderProtectionKey":    "header_protection_key",
		"ContentPaddingAddition": "content_padding_addition",
		"RekeyAfterTime":         "rekey_after_time",
		"RekeyTimeout":           "rekey_timeout",
		"RejectAfterTime":        "reject_after_time",
		"KeepaliveTimeout":       "keepalive_timeout",
		"MaxHandshakeAttempts":   "max_handshake_attempts",
		"RandomTrailers":         "random_trailers",
		"DisableCookies":         "disable_cookies",
	}
	for k, v := range a.Extra {
		if uk, ok := extraKeys[k]; ok && strings.TrimSpace(v) != "" {
			fmt.Fprintf(b, "%s=%s\n", uk, v)
		}
	}
}

// probeTUN — минимальный фиктивный TUN для пробного рукопожатия: отдаёт
// устройству один исходящий IP-пакет, входящие пакеты отбрасывает.
type probeTUN struct {
	out    chan []byte
	closed chan struct{}
	events chan tun.Event
	once   sync.Once
}

func newProbeTUN() *probeTUN {
	t := &probeTUN{
		out:    make(chan []byte, 4),
		closed: make(chan struct{}),
		events: make(chan tun.Event, 1),
	}
	t.events <- tun.EventUp
	return t
}

func (t *probeTUN) inject(pkt []byte) {
	select {
	case t.out <- pkt:
	default:
	}
}

func (t *probeTUN) File() *os.File { return nil }

func (t *probeTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case <-t.closed:
		return 0, os.ErrClosed
	case pkt := <-t.out:
		n := copy(bufs[0][offset:], pkt)
		sizes[0] = n
		return 1, nil
	}
}

func (t *probeTUN) Write(bufs [][]byte, offset int) (int, error) {
	select {
	case <-t.closed:
		return 0, os.ErrClosed
	default:
	}
	return len(bufs), nil
}

func (t *probeTUN) MTU() (int, error)        { return 1420, nil }
func (t *probeTUN) Name() (string, error)    { return "krilvox-probe", nil }
func (t *probeTUN) Events() <-chan tun.Event { return t.events }
func (t *probeTUN) BatchSize() int           { return 1 }

func (t *probeTUN) Close() error {
	t.once.Do(func() {
		close(t.closed)
		close(t.events)
	})
	return nil
}
