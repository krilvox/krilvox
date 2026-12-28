// Package wgcfg разбирает и собирает конфигурации WireGuard и AmneziaWG (включая 3.1).
package wgcfg

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"golang.org/x/crypto/curve25519"
)

type Endpoint struct {
	Host string
	Port uint16
}

func (e Endpoint) String() string {
	if strings.Contains(e.Host, ":") {
		return "[" + e.Host + "]:" + strconv.Itoa(int(e.Port))
	}
	return e.Host + ":" + strconv.Itoa(int(e.Port))
}

func ParseEndpoint(s string) (Endpoint, error) {
	s = strings.TrimSpace(s)
	var host, portStr string
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return Endpoint{}, fmt.Errorf("некорректный адрес сервера: %s", s)
		}
		host = s[1:end]
		rest := s[end+1:]
		if !strings.HasPrefix(rest, ":") {
			return Endpoint{}, fmt.Errorf("не указан порт сервера: %s", s)
		}
		portStr = rest[1:]
	} else {
		i := strings.LastIndex(s, ":")
		if i < 0 {
			return Endpoint{}, fmt.Errorf("не указан порт сервера: %s", s)
		}
		host = s[:i]
		portStr = s[i+1:]
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return Endpoint{}, fmt.Errorf("некорректный порт сервера: %s", portStr)
	}
	if host == "" {
		return Endpoint{}, errors.New("пустой адрес сервера")
	}
	return Endpoint{Host: host, Port: uint16(p)}, nil
}

type AwgParams struct {
	Jc, Jmin, Jmax     *uint16
	S1, S2, S3, S4     *uint16
	H1, H2, H3, H4     string
	IPackets           [6]string
	Extra              map[string]string
	Detected           bool
}

var awgExtraKeys = map[string]string{
	"headerprotectionkey":    "HeaderProtectionKey",
	"contentpaddingaddition": "ContentPaddingAddition",
	"rekeyaftertime":         "RekeyAfterTime",
	"rekeytimeout":           "RekeyTimeout",
	"rejectaftertime":        "RejectAfterTime",
	"keepalivetimeout":       "KeepaliveTimeout",
	"maxhandshakeattempts":   "MaxHandshakeAttempts",
	"randomtrailers":         "RandomTrailers",
	"disablecookies":         "DisableCookies",
}

// AWGExtraKeys — канонические имена дополнительных ключей 3.1.
var AWGExtraKeys = []string{
	"HeaderProtectionKey", "ContentPaddingAddition", "RekeyAfterTime", "RekeyTimeout",
	"RejectAfterTime", "KeepaliveTimeout", "MaxHandshakeAttempts", "RandomTrailers", "DisableCookies",
}

func (a *AwgParams) writeTo(b *strings.Builder) {
	line := func(k, v string) { fmt.Fprintf(b, "%s = %s\n", k, v) }
	u := func(p *uint16) string { return strconv.Itoa(int(*p)) }
	if a.Jc != nil {
		line("Jc", u(a.Jc))
	}
	if a.Jmin != nil {
		line("Jmin", u(a.Jmin))
	}
	if a.Jmax != nil {
		line("Jmax", u(a.Jmax))
	}
	for i, p := range []*uint16{a.S1, a.S2, a.S3, a.S4} {
		if p != nil {
			line("S"+strconv.Itoa(i+1), u(p))
		}
	}
	for i, v := range []string{a.H1, a.H2, a.H3, a.H4} {
		if v != "" {
			line("H"+strconv.Itoa(i+1), v)
		}
	}
	for n := 1; n <= 5; n++ {
		if a.IPackets[n] != "" {
			line("I"+strconv.Itoa(n), a.IPackets[n])
		}
	}
	for _, k := range AWGExtraKeys {
		if v, ok := a.Extra[k]; ok {
			line(k, v)
		}
	}
}

type Interface struct {
	PrivateKey     string
	Addresses      []netip.Prefix
	DNS            []netip.Addr
	ListenPort     *uint16
	MTU            *uint16
	TableOff       bool
	AWG            AwgParams
	Hooks          [][2]string
	ExtraInterface [][2]string
}

type Peer struct {
	PublicKey           string
	PresharedKey        string
	AllowedIPs          []netip.Prefix
	Endpoint            *Endpoint
	PersistentKeepalive *uint16
	ExtraPeer           [][2]string
}

type Config struct {
	Interface Interface
	Peers     []Peer
	Warnings  []string
}

func parseU16(s, name string) (*uint16, error) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v < 0 || v > 65535 {
		return nil, fmt.Errorf("%s: ожидается число 0..65535", name)
	}
	u := uint16(v)
	return &u, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("некорректный CIDR: %s", s)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("некорректный IP-адрес: %s", s)
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func Parse(raw string) (*Config, error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	cfg := &Config{}
	const (
		secNone = iota
		secIface
		secPeer
	)
	section := secNone
	sawIface := false
	sawPrivate := false
	for idx, original := range strings.Split(raw, "\n") {
		lineNo := idx + 1
		line := strings.TrimSpace(strings.TrimRight(original, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch name {
			case "interface":
				section = secIface
				sawIface = true
			case "peer":
				section = secPeer
				cfg.Peers = append(cfg.Peers, Peer{})
			default:
				return nil, fmt.Errorf("строка %d: неизвестная секция [%s]", lineNo, name)
			}
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			return nil, fmt.Errorf("строка %d: ожидается строка вида Ключ = Значение", lineNo)
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])
		switch section {
		case secNone:
			return nil, fmt.Errorf("строка %d: параметр вне секции [Interface] или [Peer]", lineNo)
		case secIface:
			if err := parseInterfaceKey(&cfg.Interface, key, val, lineNo, &cfg.Warnings, &sawPrivate); err != nil {
				return nil, err
			}
		case secPeer:
			p := &cfg.Peers[len(cfg.Peers)-1]
			if err := parsePeerKey(p, key, val, lineNo, &cfg.Warnings); err != nil {
				return nil, err
			}
		}
	}
	if !sawIface || cfg.Interface.PrivateKey == "" {
		return nil, errors.New("в [Interface] отсутствует PrivateKey")
	}
	for i, p := range cfg.Peers {
		if p.PublicKey == "" {
			return nil, fmt.Errorf("пир №%d: отсутствует PublicKey", i+1)
		}
	}
	if err := ValidateKey(cfg.Interface.PrivateKey, "PrivateKey"); err != nil {
		return nil, err
	}
	for i := range cfg.Peers {
		if err := ValidateKey(cfg.Peers[i].PublicKey, "PublicKey"); err != nil {
			return nil, err
		}
		if cfg.Peers[i].PresharedKey != "" {
			if err := ValidateKey(cfg.Peers[i].PresharedKey, "PresharedKey"); err != nil {
				return nil, err
			}
		}
	}
	return cfg, nil
}

func parseInterfaceKey(iface *Interface, key, val string, lineNo int, warnings *[]string, sawPrivate *bool) error {
	switch key {
	case "privatekey":
		iface.PrivateKey = val
		*sawPrivate = true
	case "address":
		for _, item := range splitList(val) {
			p, err := parsePrefix(item)
			if err != nil {
				return fmt.Errorf("строка %d: %w", lineNo, err)
			}
			iface.Addresses = append(iface.Addresses, p)
		}
	case "dns":
		for _, item := range splitList(val) {
			a, err := netip.ParseAddr(item)
			if err != nil {
				*warnings = append(*warnings, fmt.Sprintf("строка %d: DNS «%s» не является IP-адресом и будет проигнорирован", lineNo, item))
				continue
			}
			iface.DNS = append(iface.DNS, a)
		}
	case "listenport":
		v, err := parseU16(val, "ListenPort")
		if err != nil {
			return fmt.Errorf("строка %d: %w", lineNo, err)
		}
		iface.ListenPort = v
	case "mtu":
		v, err := parseU16(val, "MTU")
		if err != nil {
			return fmt.Errorf("строка %d: %w", lineNo, err)
		}
		iface.MTU = v
	case "table":
		if strings.EqualFold(val, "off") {
			iface.TableOff = true
		} else if !strings.EqualFold(val, "auto") {
			*warnings = append(*warnings, fmt.Sprintf("строка %d: Table = %s заменён на off (маршрутами управляет Krilvox)", lineNo, val))
		}
	case "saveconfig":
	case "preup", "postup", "predown", "postdown":
		iface.Hooks = append(iface.Hooks, [2]string{key, val})
	case "jc", "jmin", "jmax", "s1", "s2", "s3", "s4":
		v, err := parseU16(val, key)
		if err != nil {
			return fmt.Errorf("строка %d: %w", lineNo, err)
		}
		iface.AWG.Detected = true
		switch key {
		case "jc":
			iface.AWG.Jc = v
		case "jmin":
			iface.AWG.Jmin = v
		case "jmax":
			iface.AWG.Jmax = v
		case "s1":
			iface.AWG.S1 = v
		case "s2":
			iface.AWG.S2 = v
		case "s3":
			iface.AWG.S3 = v
		case "s4":
			iface.AWG.S4 = v
		}
	case "h1", "h2", "h3", "h4":
		iface.AWG.Detected = true
		switch key {
		case "h1":
			iface.AWG.H1 = val
		case "h2":
			iface.AWG.H2 = val
		case "h3":
			iface.AWG.H3 = val
		case "h4":
			iface.AWG.H4 = val
		}
	case "i1", "i2", "i3", "i4", "i5":
		iface.AWG.Detected = true
		n := int(key[1] - '0')
		if val != "" {
			iface.AWG.IPackets[n] = val
		}
	default:
		if canonical, ok := awgExtraKeys[key]; ok {
			iface.AWG.Detected = true
			if iface.AWG.Extra == nil {
				iface.AWG.Extra = map[string]string{}
			}
			if canonical == "HeaderProtectionKey" && val == "" {
				delete(iface.AWG.Extra, canonical)
			} else {
				iface.AWG.Extra[canonical] = val
			}
		} else {
			*warnings = append(*warnings, fmt.Sprintf("строка %d: неизвестный параметр Interface «%s» сохранён как есть", lineNo, key))
			iface.ExtraInterface = append(iface.ExtraInterface, [2]string{key, val})
		}
	}
	return nil
}

func parsePeerKey(peer *Peer, key, val string, lineNo int, warnings *[]string) error {
	switch key {
	case "publickey":
		peer.PublicKey = val
	case "presharedkey":
		peer.PresharedKey = val
	case "allowedips":
		for _, item := range splitList(val) {
			p, err := parsePrefix(item)
			if err != nil {
				return fmt.Errorf("строка %d: %w", lineNo, err)
			}
			peer.AllowedIPs = append(peer.AllowedIPs, p)
		}
	case "endpoint":
		ep, err := ParseEndpoint(val)
		if err != nil {
			return fmt.Errorf("строка %d: %w", lineNo, err)
		}
		peer.Endpoint = &ep
	case "persistentkeepalive":
		v, err := parseU16(val, "PersistentKeepalive")
		if err != nil {
			return fmt.Errorf("строка %d: %w", lineNo, err)
		}
		peer.PersistentKeepalive = v
	default:
		*warnings = append(*warnings, fmt.Sprintf("строка %d: неизвестный параметр Peer «%s» сохранён как есть", lineNo, key))
		peer.ExtraPeer = append(peer.ExtraPeer, [2]string{key, val})
	}
	return nil
}

func ValidateKey(value, name string) error {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(b) != 32 {
		return fmt.Errorf("%s: ожидается ключ WireGuard в base64 (32 байта)", name)
	}
	return nil
}

func DerivePublicKey(privateB64 string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privateB64))
	if err != nil || len(b) != 32 {
		return "", errors.New("некорректный приватный ключ")
	}
	pub, err := curve25519.X25519(b, curve25519.Basepoint)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pub), nil
}

func (c *Config) IsAWG() bool { return c.Interface.AWG.Detected }

func (c *Config) AWGVersionHint() string {
	if !c.IsAWG() {
		return ""
	}
	if len(c.Interface.AWG.Extra) > 0 || c.Interface.AWG.S3 != nil || c.Interface.AWG.S4 != nil ||
		c.Interface.AWG.IPackets[1] != "" {
		return "3.1"
	}
	return "2.0+"
}

func (c *Config) AllowedIPs() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range c.Peers {
		out = append(out, p.AllowedIPs...)
	}
	return out
}

// RuntimeConfig — конфиг для службы туннеля: DNS и маршруты ведёт Krilvox,
// хуки отбрасываются, Table принудительно off.
func (c *Config) RuntimeConfig() string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\n", c.Interface.PrivateKey)
	addrs := make([]string, 0, len(c.Interface.Addresses))
	for _, a := range c.Interface.Addresses {
		addrs = append(addrs, a.String())
	}
	fmt.Fprintf(&b, "Address = %s\n", strings.Join(addrs, ", "))
	if c.Interface.ListenPort != nil {
		fmt.Fprintf(&b, "ListenPort = %d\n", *c.Interface.ListenPort)
	}
	if c.Interface.MTU != nil {
		fmt.Fprintf(&b, "MTU = %d\n", *c.Interface.MTU)
	}
	b.WriteString("Table = off\n")
	c.Interface.AWG.writeTo(&b)
	for _, kv := range c.Interface.ExtraInterface {
		fmt.Fprintf(&b, "%s = %s\n", kv[0], kv[1])
	}
	for _, p := range c.Peers {
		b.WriteString("\n[Peer]\n")
		fmt.Fprintf(&b, "PublicKey = %s\n", p.PublicKey)
		if p.PresharedKey != "" {
			fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
		}
		allowed := make([]string, 0, len(p.AllowedIPs))
		for _, a := range p.AllowedIPs {
			allowed = append(allowed, a.String())
		}
		fmt.Fprintf(&b, "AllowedIPs = %s\n", strings.Join(allowed, ", "))
		if p.Endpoint != nil {
			fmt.Fprintf(&b, "Endpoint = %s\n", p.Endpoint.String())
		}
		if p.PersistentKeepalive != nil {
			fmt.Fprintf(&b, "PersistentKeepalive = %d\n", *p.PersistentKeepalive)
		}
		for _, kv := range p.ExtraPeer {
			fmt.Fprintf(&b, "%s = %s\n", kv[0], kv[1])
		}
	}
	return b.String()
}

// EndpointHosts — список host:port всех пиров.
func (c *Config) EndpointHosts() []Endpoint {
	var out []Endpoint
	for _, p := range c.Peers {
		if p.Endpoint != nil {
			out = append(out, *p.Endpoint)
		}
	}
	return out
}

// EffectiveRouteStrings — AllowedIPs без лишних префиксов (как их ждёт UI).
func (c *Config) EffectiveRouteStrings() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range c.AllowedIPs() {
		s := p.Masked().String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (c *Config) SummaryLine() string {
	var b strings.Builder
	b.WriteString("Адрес: ")
	for i, a := range c.Interface.Addresses {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.String())
	}
	if eps := c.EndpointHosts(); len(eps) > 0 {
		b.WriteString(" → ")
		b.WriteString(eps[0].String())
	}
	return b.String()
}

// NormalizeRoutes приводит ввод пользователя к каноническим CIDR.
func NormalizeRoutes(list []string) []string {
	var out []string
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, err := parsePrefix(item)
		if err != nil {
			continue
		}
		s := p.String()
		dup := false
		for _, o := range out {
			if o == s {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, s)
		}
	}
	return out
}

// SplitDNS проверяет список IP-адресов DNS; возвращает валидные и ошибки.
func SplitDNS(list []string) ([]string, []string) {
	var ok, bad []string
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, err := netip.ParseAddr(item); err != nil {
			bad = append(bad, item)
		} else {
			ok = append(ok, item)
		}
	}
	return ok, bad
}

// DNSIPs — DNS-серверы интерфейса в виде строк.
func (c *Config) DNSIPs() []string {
	var out []string
	for _, a := range c.Interface.DNS {
		out = append(out, a.String())
	}
	return out
}

// LookupHost — обёртка net.LookupIP для тестов/проверок.
func LookupHost(host string) ([]net.IP, error) { return net.LookupIP(host) }
