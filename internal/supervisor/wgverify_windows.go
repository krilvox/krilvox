//go:build windows

package supervisor

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/ipc/namedpipe"

	"krilvox/internal/profiles"
	"krilvox/internal/wgcfg"
)

const (
	wgUAPIPipePrefix   = `\\.\pipe\ProtectedPrefix\Administrators\AmneziaWG\`
	wgHandshakeTimeout = 7 * time.Second
)

// verifyWGHandshake проверяет, что после поднятия интерфейса WireGuard/AWG
// реально прошло рукопожатие с сервером. Пока рукопожатия нет, туннель
// неработоспособен, даже если адаптер и маршруты уже созданы.
func (s *Supervisor) verifyWGHandshake(p *profiles.Loaded, tunnelName string) error {
	if p == nil || p.WG == nil {
		return nil
	}
	target, local, ok := wgHandshakeTarget(p.WG)
	if !ok {
		return nil
	}
	start := time.Now()
	triggerWGHandshake(target, local)
	deadline := start.Add(wgHandshakeTimeout)
	retriggered := 0
	var lastErr error
	for {
		if sec, err := wgUAPIHandshake(tunnelName); err == nil {
			lastErr = nil
			if sec > 0 {
				ms := int(time.Since(start).Milliseconds())
				if ms < 1 {
					ms = 1
				}
				s.log("info", fmt.Sprintf("«%s»: рукопожатие WireGuard установлено за %d мс", p.Meta.Name, ms))
				s.latencies[p.Meta.ID] = ms
				return nil
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			break
		}
		elapsed := time.Since(start)
		if (retriggered == 0 && elapsed >= 1200*time.Millisecond) ||
			(retriggered == 1 && elapsed >= 3000*time.Millisecond) {
			triggerWGHandshake(target, local)
			retriggered++
		}
		time.Sleep(80 * time.Millisecond)
	}
	if lastErr != nil {
		return fmt.Errorf("сервер WireGuard не ответил на рукопожатие за %d с (проверьте адрес, порт и ключи профиля; UAPI: %v)",
			int(wgHandshakeTimeout.Seconds()), lastErr)
	}
	return fmt.Errorf("сервер WireGuard не ответил на рукопожатие за %d с (проверьте адрес, порт и ключи профиля)",
		int(wgHandshakeTimeout.Seconds()))
}

// wgHandshakeTarget выбирает адрес для исходящего UDP-пакета, который
// запускает рукопожатие WireGuard: пакет должен попасть в маршрут туннеля.
// Второй результат — локальный адрес туннеля для явного выбора источника.
func wgHandshakeTarget(cfg *wgcfg.Config) (netip.Addr, netip.Addr, bool) {
	local := map[netip.Addr]bool{}
	var local4, local6 netip.Addr
	for _, a := range cfg.Interface.Addresses {
		addr := a.Addr()
		local[addr] = true
		if addr.Is4() && !local4.IsValid() && !addr.IsUnspecified() {
			local4 = addr
		}
		if addr.Is6() && !local6.IsValid() && !addr.IsUnspecified() {
			local6 = addr
		}
	}
	for _, pref := range cfg.AllowedIPs() {
		pref = pref.Masked()
		var target netip.Addr
		switch {
		case pref.Bits() == 0 && pref.Addr().Is4():
			target = netip.MustParseAddr("1.1.1.1")
		case pref.Bits() == 0:
			target = netip.MustParseAddr("2606:4700:4700::1111")
		case pref.Bits() == pref.Addr().BitLen():
			target = pref.Addr()
		default:
			target = pref.Addr().Next()
			if !pref.Contains(target) {
				continue
			}
		}
		if local[target] {
			continue
		}
		src := local4
		if target.Is6() {
			src = local6
		}
		return target, src, true
	}
	return netip.Addr{}, netip.Addr{}, false
}

// triggerWGHandshake отправляет один UDP-пакет через туннель: WireGuard
// инициирует рукопожатие при первом исходящем пакете для пира.
func triggerWGHandshake(target, local netip.Addr) {
	network := "udp4"
	if target.Is6() {
		network = "udp6"
	}
	var laddr *net.UDPAddr
	if local.IsValid() {
		laddr = &net.UDPAddr{IP: net.IP(local.AsSlice())}
	}
	c, err := net.DialUDP(network, laddr, &net.UDPAddr{IP: net.IP(target.AsSlice()), Port: 9})
	if err != nil {
		return
	}
	_, _ = c.Write([]byte{0})
	_ = c.Close()
}

// wgUAPIHandshake читает время последнего рукопожатия (unix-секунды) через
// UAPI-канал службы AmneziaWG.
func wgUAPIHandshake(tunnelName string) (int64, error) {
	conn, err := (&namedpipe.DialConfig{}).DialTimeout(wgUAPIPipePrefix+tunnelName, time.Second)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, "get=1\n\n"); err != nil {
		return 0, err
	}
	br := bufio.NewReader(conn)
	var last int64
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return 0, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "last_handshake_time_sec="); ok {
			sec, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if perr == nil && sec > last {
				last = sec
			}
		}
	}
	return last, nil
}
