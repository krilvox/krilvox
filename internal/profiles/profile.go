// Package profiles связывает метаданные профиля с разобранной конфигурацией.
package profiles

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"krilvox/internal/model"
	"krilvox/internal/sub"
	"krilvox/internal/wgcfg"
	"krilvox/internal/xraycfg"
)

type Loaded struct {
	Meta model.ProfileMeta
	Raw  string
	WG   *wgcfg.Config
	Xray map[string]any
}

type EndpointHost struct {
	Host string
	Port int
}

func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "p-" + hex.EncodeToString(b[:])
}

func ShortID(id string) string {
	parts := strings.Split(id, "-")
	tail := parts[len(parts)-1]
	if len(tail) > 6 {
		tail = tail[:6]
	}
	return tail
}

// TunnelName — имя службы/адаптера: допустимые символы и не длиннее 32.
func TunnelName(name, id string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteByte(byte(strings.ToLower(string(r))[0]))
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
		if b.Len() >= 14 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	base := "kr-" + ShortID(id)
	if slug != "" {
		base = base + "-" + slug
	}
	if len(base) > 32 {
		base = base[:32]
	}
	return base
}

func XrayInterface(id string) string { return "krx" + ShortID(id) }

// ParseForEngine разбирает конфиг; для Xray принимает JSON или share-ссылку.
func ParseForEngine(engine model.EngineKind, raw string) (*Loaded, error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	if engine == model.EngineXray {
		text := strings.TrimSpace(raw)
		if sub.IsShareURI(text) {
			cfg, err := sub.URIToConfig(text)
			if err != nil {
				return nil, err
			}
			if err := xraycfg.ValidateBasic(cfg); err != nil {
				return nil, err
			}
			pretty, _ := xraycfg.MarshalPretty(cfg)
			return &Loaded{Xray: cfg, Raw: string(pretty)}, nil
		}
		cfg, err := xraycfg.Parse(text)
		if err != nil {
			return nil, err
		}
		return &Loaded{Xray: cfg, Raw: raw}, nil
	}
	cfg, err := wgcfg.Parse(raw)
	if err != nil {
		return nil, err
	}
	return &Loaded{WG: cfg, Raw: raw}, nil
}

func (l *Loaded) EffectiveRoutes() []string {
	if len(l.Meta.RouteOverride) > 0 {
		return wgcfg.NormalizeRoutes(l.Meta.RouteOverride)
	}
	if l.WG != nil {
		return l.WG.EffectiveRouteStrings()
	}
	return xraycfg.DefaultRoutes()
}

func (l *Loaded) RoutePrefixes() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range l.EffectiveRoutes() {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

func (l *Loaded) EndpointHosts() []EndpointHost {
	if l.WG != nil {
		var out []EndpointHost
		for _, ep := range l.WG.EndpointHosts() {
			out = append(out, EndpointHost{Host: ep.Host, Port: int(ep.Port)})
		}
		return out
	}
	if l.Xray != nil {
		var out []EndpointHost
		for _, ep := range xraycfg.ServerEndpoints(l.Xray) {
			out = append(out, EndpointHost{Host: ep.Host, Port: ep.Port})
		}
		return out
	}
	return nil
}

func (l *Loaded) EndpointStrings() []string {
	var out []string
	for _, ep := range l.EndpointHosts() {
		out = append(out, fmt.Sprintf("%s:%d", ep.Host, ep.Port))
	}
	sort.Strings(out)
	return out
}

func (l *Loaded) DNSServers() []string {
	if len(l.Meta.DNSOverride) > 0 {
		return append([]string(nil), l.Meta.DNSOverride...)
	}
	if l.WG != nil {
		return l.WG.DNSIPs()
	}
	return nil
}

func (l *Loaded) SummaryLine() string {
	if l.WG != nil {
		return l.WG.SummaryLine()
	}
	d := xraycfg.ExtractDetails(l.Xray)
	if d != nil {
		return fmt.Sprintf("%s %s:%d (%s/%s)", d.Protocol, d.Server, d.Port, d.Transport, d.Security)
	}
	return "Xray"
}

// RestoreProfiles строит Loaded из сохранённых метаданных и текста конфига.
func Restore(meta model.ProfileMeta, raw string) (*Loaded, error) {
	parsed, err := ParseForEngine(meta.Engine, raw)
	if err != nil {
		return nil, err
	}
	parsed.Meta = meta
	return parsed, nil
}

// Warnings — предупреждения разбора (для предпросмотра в редакторе).
func (l *Loaded) Warnings() []string {
	if l.WG != nil {
		return l.WG.Warnings
	}
	return nil
}
