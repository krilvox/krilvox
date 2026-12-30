//go:build windows

package platform

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"
)

func ipNetOfPrefix(p netip.Prefix) net.IPNet {
	p = p.Masked()
	return net.IPNet{
		IP:   net.IP(p.Addr().AsSlice()),
		Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen()),
	}
}

func sameIPNet(a net.IPNet, b net.IPNet) bool {
	am, ab := a.Mask.Size()
	bm, bb := b.Mask.Size()
	if ab == 0 || bb == 0 || am != bm || ab != bb {
		return false
	}
	return a.IP.Mask(a.Mask).Equal(b.IP.Mask(b.Mask))
}

func addRouteNative(ifIndex uint32, prefix, nextHop string, metric uint32) error {
	p, err := netip.ParsePrefix(prefix)
	if err != nil {
		return fmt.Errorf("некорректный маршрут %s: %w", prefix, err)
	}
	luid, err := winipcfg.LUIDFromIndex(ifIndex)
	if err != nil {
		return fmt.Errorf("интерфейс %d не найден: %w", ifIndex, err)
	}
	nh := net.ParseIP(nextHop)
	if nh == nil {
		return fmt.Errorf("некорректный шлюз маршрута %s: %s", prefix, nextHop)
	}
	dest := ipNetOfPrefix(p)
	// Убираем точное совпадение (маршрут мог остаться от прошлого запуска),
	// затем добавляем заново — операция идемпотентна.
	if rows, err := winipcfg.GetIPForwardTable2(winipcfg.AddressFamily(windows.AF_UNSPEC)); err == nil {
		for i := range rows {
			r := &rows[i]
			if r.InterfaceIndex != ifIndex || !sameIPNet(r.DestinationPrefix.IPNet(), dest) {
				continue
			}
			rnh := r.NextHop.IP()
			if rnh != nil && rnh.Equal(nh) {
				_ = r.Delete()
			}
		}
	}
	if err := luid.AddRoute(dest, nh, metric); err != nil {
		// «Уже существует» считаем успехом.
		if row, gerr := luid.Route(dest, nh); gerr == nil && row != nil {
			return nil
		}
		return fmt.Errorf("маршрут %s: %w", prefix, err)
	}
	return nil
}

func removeRouteNative(ifIndex uint32, prefix, nextHop string) error {
	p, err := netip.ParsePrefix(prefix)
	if err != nil {
		return nil
	}
	nh := net.ParseIP(nextHop)
	if nh == nil {
		return nil
	}
	dest := ipNetOfPrefix(p)
	rows, err := winipcfg.GetIPForwardTable2(winipcfg.AddressFamily(windows.AF_UNSPEC))
	if err != nil {
		return nil
	}
	for i := range rows {
		r := &rows[i]
		if r.InterfaceIndex != ifIndex || !sameIPNet(r.DestinationPrefix.IPNet(), dest) {
			continue
		}
		rnh := r.NextHop.IP()
		if rnh != nil && rnh.Equal(nh) {
			_ = r.Delete()
		}
	}
	return nil
}

func setInterfaceMetricNative(ifIndex uint32, family string, metric uint32) error {
	luid, err := winipcfg.LUIDFromIndex(ifIndex)
	if err != nil {
		return fmt.Errorf("интерфейс %d не найден: %w", ifIndex, err)
	}
	af := winipcfg.AddressFamily(windows.AF_INET)
	if strings.EqualFold(family, "IPv6") {
		af = winipcfg.AddressFamily(windows.AF_INET6)
	}
	row, err := luid.IPInterface(af)
	if err != nil {
		return fmt.Errorf("метрика интерфейса %d: %w", ifIndex, err)
	}
	row.UseAutomaticMetric = false
	row.Metric = metric
	if err := row.Set(); err != nil {
		return fmt.Errorf("метрика интерфейса %d: %w", ifIndex, err)
	}
	return nil
}
