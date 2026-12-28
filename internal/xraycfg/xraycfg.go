// Package xraycfg разбирает и собирает рабочие конфигурации Xray (26+).
package xraycfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	TTUNTag   = "kr-tun"
	SocksTag  = "kr-socks"
	DNSOutTag = "kr-dns-out"
)

var dnsUpstreams = []string{"1.1.1.1", "8.8.8.8"}

var keepTopLevel = []string{"log", "dns", "routing", "policy", "outbounds", "transport", "fakedns", "remarks",
	"burstObservatory", "observatory", "metrics", "stats"}

type Runtime struct {
	Value         map[string]any
	InterfaceName string
	GatewayV4     string
	GatewayV6     string
	DNSV4         string
	DNSV6         string
	SocksPort     int
}

func (r *Runtime) AdapterIPs() []string { return []string{r.GatewayV4, r.GatewayV6} }
func (r *Runtime) AdapterDNS() []string { return []string{r.DNSV4, r.DNSV6} }

func Parse(raw string) (map[string]any, error) {
	var v any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(raw, "\ufeff")), &v); err != nil {
		return nil, fmt.Errorf("некорректный JSON Xray: %w", err)
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("конфиг Xray должен быть JSON-объектом")
	}
	if err := ValidateBasic(obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func ValidateBasic(obj map[string]any) error {
	raw, ok := obj["outbounds"]
	if !ok {
		return errors.New("в конфиге Xray нет массива outbounds")
	}
	arr, ok := raw.([]any)
	if !ok {
		return errors.New("в конфиге Xray нет массива outbounds")
	}
	if len(arr) == 0 {
		return errors.New("в конфиге Xray нет ни одного outbound")
	}
	proxyLike := 0
	for i, item := range arr {
		o, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("outbounds[%d] должен быть объектом", i)
		}
		proto, _ := o["protocol"].(string)
		if proto == "" {
			return fmt.Errorf("outbounds[%d] без поля protocol", i)
		}
		if !isDirectProto(proto) {
			proxyLike++
		}
	}
	if proxyLike == 0 {
		return errors.New("в outbounds нет проксирующего outbound (vless/vmess/trojan/shadowsocks/...)")
	}
	return nil
}

func isDirectProto(p string) bool {
	switch p {
	case "freedom", "blackhole", "dns", "loopback":
		return true
	}
	return false
}

func OutboundCount(obj map[string]any) int {
	arr, _ := obj["outbounds"].([]any)
	n := 0
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		if p, _ := o["protocol"].(string); !isDirectProto(p) {
			n++
		}
	}
	return n
}

func DefaultRoutes() []string { return []string{"0.0.0.0/0", "::/0"} }

type Endpoint struct {
	Host string
	Port int
}

func ServerEndpoints(cfg map[string]any) []Endpoint {
	var out []Endpoint
	arr, _ := cfg["outbounds"].([]any)
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		if p, _ := o["protocol"].(string); isDirectProto(p) {
			continue
		}
		settings, _ := o["settings"].(map[string]any)
		if settings == nil {
			continue
		}
		for _, key := range []string{"vnext", "servers"} {
			list, _ := settings[key].([]any)
			for _, e := range list {
				if m, ok := e.(map[string]any); ok {
					if ep, ok := endpointFrom(m["address"], m["port"]); ok {
						out = append(out, ep)
					}
				}
			}
		}
		if ep, ok := endpointFrom(settings["address"], settings["port"]); ok {
			out = append(out, ep)
		}
		if peers, ok := settings["peers"].([]any); ok {
			for _, p := range peers {
				pm, _ := p.(map[string]any)
				if epStr, _ := pm["endpoint"].(string); epStr != "" {
					if host, port, ok := splitHostPortLoose(epStr); ok {
						out = append(out, Endpoint{host, port})
					}
				}
			}
		}
	}
	seen := map[Endpoint]bool{}
	var uniq []Endpoint
	for _, e := range out {
		if !seen[e] {
			seen[e] = true
			uniq = append(uniq, e)
		}
	}
	return uniq
}

func endpointFrom(addrAny, portAny any) (Endpoint, bool) {
	host, _ := addrAny.(string)
	host = strings.TrimSpace(host)
	if host == "" {
		return Endpoint{}, false
	}
	port := 0
	switch p := portAny.(type) {
	case float64:
		port = int(p)
	case string:
		port, _ = strconv.Atoi(p)
	case int:
		port = p
	case json.Number:
		port, _ = strconv.Atoi(p.String())
	}
	if port <= 0 || port > 65535 {
		return Endpoint{}, false
	}
	return Endpoint{Host: host, Port: port}, true
}

func splitHostPortLoose(s string) (string, int, bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", 0, false
	}
	host := strings.Trim(s[:i], "[]")
	p, err := strconv.Atoi(s[i+1:])
	if err != nil || p <= 0 || p > 65535 || host == "" {
		return "", 0, false
	}
	return host, p, true
}

func deepCopyMap(m map[string]any) map[string]any {
	data, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out
}

func BuildRuntime(cfg map[string]any, slot int, socksPort int) (*Runtime, error) {
	if err := ValidateBasic(cfg); err != nil {
		return nil, err
	}
	if slot < 1 || slot > 60 {
		return nil, errors.New("внутренняя ошибка: слот TUN должен быть 1..60")
	}
	src := deepCopyMap(cfg)
	root := map[string]any{}
	for _, key := range keepTopLevel {
		if v, ok := src[key]; ok {
			root[key] = v
		}
	}
	var outbounds []any
	if v, ok := root["outbounds"].([]any); ok {
		outbounds = v
	}
	usedTags := map[string]bool{}
	for i, it := range outbounds {
		o, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("outbounds[%d] не объект", i)
		}
		if tag, _ := o["tag"].(string); tag != "" {
			if usedTags[tag] {
				return nil, fmt.Errorf("в outbounds повторяется тег «%s»", tag)
			}
			usedTags[tag] = true
		}
	}
	for i, it := range outbounds {
		o := it.(map[string]any)
		if tag, _ := o["tag"].(string); tag == "" {
			cand := fmt.Sprintf("out-%d", i)
			for usedTags[cand] {
				cand += "_"
			}
			usedTags[cand] = true
			o["tag"] = cand
		}
	}
	for _, it := range outbounds {
		o := it.(map[string]any)
		if err := migrateLegacyOutbound(o); err != nil {
			return nil, err
		}
	}
	for _, it := range outbounds {
		o := it.(map[string]any)
		if outboundHasDomainServer(o) {
			ensureDomainStrategy(o)
		}
	}
	// Xray по умолчанию отправляет трафик в первый outbound. Если первым стоит
	// direct/block, а проксирующий — дальше, поднимаем прокси на первое место.
	root["outbounds"] = outbounds
	if proxyIdx := firstProxyOutboundIndex(outbounds); proxyIdx > 0 {
		p := outbounds[proxyIdx]
		copy(outbounds[1:proxyIdx+1], outbounds[0:proxyIdx])
		outbounds[0] = p
	}
	dnsTag := ""
	for _, it := range outbounds {
		o, _ := it.(map[string]any)
		if p, _ := o["protocol"].(string); p == "dns" {
			if t, _ := o["tag"].(string); t != "" {
				dnsTag = t
				break
			}
		}
	}
	if dnsTag == "" {
		tag := DNSOutTag
		for usedTags[tag] {
			tag += "_"
		}
		usedTags[tag] = true
		outbounds = append(outbounds, map[string]any{"tag": tag, "protocol": "dns"})
		dnsTag = tag
	}
	root["outbounds"] = outbounds

	dnsObj, _ := root["dns"].(map[string]any)
	if dnsObj == nil {
		dnsObj = map[string]any{}
	}
	if arr, _ := dnsObj["servers"].([]any); len(arr) == 0 {
		var servers []any
		for _, s := range dnsUpstreams {
			servers = append(servers, s)
		}
		dnsObj["servers"] = servers
	}
	root["dns"] = dnsObj

	routing, _ := root["routing"].(map[string]any)
	if routing == nil {
		routing = map[string]any{}
	}
	rules, _ := routing["rules"].([]any)
	dnsRule := map[string]any{
		"type": "field", "inboundTag": []any{TTUNTag}, "port": "53", "outboundTag": dnsTag,
	}
	rules = append([]any{dnsRule}, rules...)
	routing["rules"] = rules
	root["routing"] = routing

	iface := fmt.Sprintf("krx%02x", slot)
	gw4 := fmt.Sprintf("198.18.%d.1/30", slot)
	gw6 := fmt.Sprintf("fd00:6b72:3a00:%x::1/126", slot)
	dns4 := fmt.Sprintf("198.18.%d.2", slot)
	dns6 := fmt.Sprintf("fd00:6b72:3a00:%x::2", slot)

	sniffing := map[string]any{
		"enabled": true, "destOverride": []any{"http", "tls", "quic"}, "routeOnly": false,
	}
	inbounds := []any{
		map[string]any{
			"tag": SocksTag, "listen": "127.0.0.1", "port": socksPort, "protocol": "socks",
			"settings": map[string]any{"auth": "noauth", "udp": true},
			"sniffing": map[string]any{
				"enabled": true, "destOverride": []any{"http", "tls", "quic"}, "routeOnly": true,
			},
		},
		map[string]any{
			"tag": TTUNTag, "port": 0, "protocol": "tun",
			"settings": map[string]any{
				"name": iface, "desc": "Krilvox", "mtu": 1500,
				"gateway": []any{gw4, gw6}, "dns": []any{dns4, dns6},
				"autoOutboundsInterface": "auto",
			},
			"sniffing": sniffing,
		},
	}
	root["inbounds"] = inbounds
	return &Runtime{
		Value: root, InterfaceName: iface, GatewayV4: gw4, GatewayV6: gw6,
		DNSV4: dns4, DNSV6: dns6, SocksPort: socksPort,
	}, nil
}

func migrateLegacyOutbound(o map[string]any) error {
	proto, _ := o["protocol"].(string)
	settings, ok := o["settings"].(map[string]any)
	if !ok {
		return nil
	}
	switch proto {
	case "vless", "vmess":
		legacy, exists := settings["vnext"]
		if !exists {
			return nil
		}
		delete(settings, "vnext")
		arr, _ := legacy.([]any)
		if len(arr) != 1 {
			return fmt.Errorf("%s: старый формат vnext должен содержать ровно один сервер (найдено %d)", proto, len(arr))
		}
		entry, ok := arr[0].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: vnext[0] должен быть объектом", proto)
		}
		users, _ := entry["users"].([]any)
		if len(users) > 1 {
			return fmt.Errorf("%s: несколько users в одном outbound не поддерживаются новым Xray — разделите на outbounds", proto)
		}
		if len(users) == 1 {
			if u, ok := users[0].(map[string]any); ok {
				for k, v := range u {
					if _, exists := settings[k]; !exists {
						settings[k] = v
					}
				}
			}
		}
		for _, k := range []string{"address", "port"} {
			if v, ok := entry[k]; ok {
				settings[k] = v
			}
		}
	case "trojan", "shadowsocks":
		legacy, exists := settings["servers"]
		if !exists {
			return nil
		}
		delete(settings, "servers")
		arr, _ := legacy.([]any)
		if len(arr) != 1 {
			return fmt.Errorf("%s: старый формат servers должен содержать ровно один сервер (найдено %d)", proto, len(arr))
		}
		entry, ok := arr[0].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: servers[0] должен быть объектом", proto)
		}
		for _, k := range []string{"address", "port", "password", "method", "level", "email"} {
			if v, ok := entry[k]; ok {
				settings[k] = v
			}
		}
	}
	return nil
}

func outboundHasDomainServer(o map[string]any) bool {
	settings, _ := o["settings"].(map[string]any)
	if settings == nil {
		return false
	}
	hosts := []string{}
	for _, key := range []string{"vnext", "servers"} {
		if list, ok := settings[key].([]any); ok {
			for _, it := range list {
				if m, ok := it.(map[string]any); ok {
					if h, _ := m["address"].(string); h != "" {
						hosts = append(hosts, h)
					}
				}
			}
		}
	}
	if h, _ := settings["address"].(string); h != "" {
		hosts = append(hosts, h)
	}
	for _, h := range hosts {
		if !isIP(h) {
			return true
		}
	}
	return false
}

func isIP(s string) bool {
	s = strings.Trim(s, "[]")
	if strings.Contains(s, ":") {
		// грубая проверка IPv6
		for _, r := range s {
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') && r != ':' && r != '.' {
				return false
			}
		}
		return strings.Count(s, ":") >= 2
	}
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return false
		}
	}
	return true
}

func ensureDomainStrategy(o map[string]any) {
	stream, _ := o["streamSettings"].(map[string]any)
	if stream == nil {
		stream = map[string]any{}
		o["streamSettings"] = stream
	}
	sockopt, _ := stream["sockopt"].(map[string]any)
	if sockopt == nil {
		sockopt = map[string]any{}
		stream["sockopt"] = sockopt
	}
	if _, ok := sockopt["domainStrategy"]; !ok {
		sockopt["domainStrategy"] = "UseIP"
	}
}

type Details struct {
	Protocol  string
	Server    string
	Port      int
	Transport string
	Security  string
	SNI       string
	Flow      string
}

func ExtractDetails(cfg map[string]any) *Details {
	arr, _ := cfg["outbounds"].([]any)
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		proto, _ := o["protocol"].(string)
		if isDirectProto(proto) || proto == "" {
			continue
		}
		d := &Details{Protocol: proto}
		settings, _ := o["settings"].(map[string]any)
		if settings != nil {
			d.Server, _ = settings["address"].(string)
			d.Flow, _ = settings["flow"].(string)
			switch p := settings["port"].(type) {
			case float64:
				d.Port = int(p)
			case string:
				d.Port, _ = strconv.Atoi(p)
			case int:
				d.Port = p
			}
			// старый формат
			if d.Server == "" {
				if arr, ok := settings["vnext"].([]any); ok && len(arr) > 0 {
					if m, ok := arr[0].(map[string]any); ok {
						d.Server, _ = m["address"].(string)
						if pf, ok := m["port"].(float64); ok {
							d.Port = int(pf)
						}
					}
				}
			}
			if d.Server == "" {
				if arr, ok := settings["servers"].([]any); ok && len(arr) > 0 {
					if m, ok := arr[0].(map[string]any); ok {
						d.Server, _ = m["address"].(string)
						if pf, ok := m["port"].(float64); ok {
							d.Port = int(pf)
						}
					}
				}
			}
		}
		stream, _ := o["streamSettings"].(map[string]any)
		if stream != nil {
			d.Transport, _ = stream["network"].(string)
			d.Security, _ = stream["security"].(string)
			if tls, ok := stream["tlsSettings"].(map[string]any); ok {
				d.SNI, _ = tls["serverName"].(string)
			}
			if r, ok := stream["realitySettings"].(map[string]any); ok {
				if sni, _ := r["serverName"].(string); sni != "" {
					d.SNI = sni
				}
			}
		}
		if d.Transport == "" {
			d.Transport = "raw"
		}
		if d.Security == "" {
			d.Security = "none"
		}
		return d
	}
	return nil
}

// MarshalPretty сериализует конфиг с отступами.
func MarshalPretty(v any) ([]byte, error) {
	return json.MarshalIndent(v, "", "  ")
}

func firstProxyOutboundIndex(outbounds []any) int {
	for i, it := range outbounds {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		p, _ := o["protocol"].(string)
		if p != "" && !isDirectProto(p) {
			return i
		}
	}
	return -1
}
