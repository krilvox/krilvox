package sub

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// isClashYAML определяет формат Clash/Mihomo по ключу proxies: верхнего уровня.
func isClashYAML(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "proxies:") {
			return true
		}
	}
	return false
}

// parseClashYAML разбирает предпочтительный для Clash/Mihomo YAML-профиль
// (список proxies) и превращает поддержанные Xray типы в outbounds.
func parseClashYAML(text string) ([]Entry, error) {
	var root map[string]any
	if err := yaml.Unmarshal([]byte(text), &root); err != nil {
		return nil, fmt.Errorf("некорректный Clash YAML: %w", err)
	}
	list := yList(root["proxies"])
	if len(list) == 0 {
		return nil, errors.New("в Clash YAML нет списка proxies")
	}
	var out []Entry
	var reasons []string
	for _, it := range list {
		m := yMap(it)
		if m == nil {
			continue
		}
		e, ok, reason := clashProxyToEntry(m)
		if !ok {
			if reason != "" {
				reasons = append(reasons, reason)
			}
			continue
		}
		if !supportedByXray(e.Config) {
			reasons = append(reasons, e.Name+": не поддерживается Xray 26")
			continue
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		if len(reasons) > 0 {
			return nil, fmt.Errorf("в Clash YAML нет поддерживаемых серверов: %s", strings.Join(reasons, "; "))
		}
		return nil, errors.New("в Clash YAML нет прокси")
	}
	return out, nil
}

func yStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	return ""
}

func yMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func yList(v any) []any {
	l, _ := v.([]any)
	return l
}

func yInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}

func yBool(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

func clashProxyToEntry(m map[string]any) (Entry, bool, string) {
	name := strings.TrimSpace(yStr(m["name"]))
	typ := strings.ToLower(strings.TrimSpace(yStr(m["type"])))
	server := strings.TrimSpace(yStr(m["server"]))
	port := yInt(m["port"])
	if server == "" || port <= 0 || port > 65535 {
		return Entry{}, false, fmt.Sprintf("%s: нет server/port", name)
	}
	switch typ {
	case "vless":
		return clashVLESS(m, name, server, port)
	case "vmess":
		return clashVMess(m, name, server, port)
	case "trojan":
		return clashTrojan(m, name, server, port)
	case "ss", "shadowsocks":
		return clashSS(m, name, server, port)
	case "direct", "dns", "reject":
		return Entry{}, false, ""
	}
	return Entry{}, false, fmt.Sprintf("%s: тип %s не поддерживается Xray", name, typ)
}

// clashStreamParams собирает параметры для buildStream из полей Clash.
func clashStreamParams(m map[string]any, server, defaultSNI string) (map[string]string, error) {
	params := map[string]string{}
	network := strings.ToLower(strings.TrimSpace(yStr(m["network"])))
	if network == "" {
		network = "tcp"
	}
	params["type"] = network
	switch network {
	case "ws":
		if ws := yMap(m["ws-opts"]); ws != nil {
			if p := yStr(ws["path"]); p != "" {
				params["path"] = p
			}
			if h := yMap(ws["headers"]); h != nil {
				params["host"] = firstNonEmpty(yStr(h["Host"]), yStr(h["host"]))
			}
		}
	case "grpc":
		if g := yMap(m["grpc-opts"]); g != nil {
			params["serviceName"] = yStr(g["grpc-service-name"])
		}
	case "httpupgrade":
		if g := yMap(m["httpupgrade-opts"]); g != nil {
			params["path"] = yStr(g["path"])
			if h := yMap(g["headers"]); h != nil {
				params["host"] = firstNonEmpty(yStr(h["Host"]), yStr(h["host"]))
			}
		}
	case "xhttp":
		params["path"] = yStr(m["path"])
		if x := yMap(m["xhttp-opts"]); x != nil {
			if p := yStr(x["path"]); p != "" {
				params["path"] = p
			}
			if md := yStr(x["mode"]); md != "" {
				params["mode"] = md
			}
			if h := yMap(x["headers"]); h != nil {
				params["host"] = firstNonEmpty(yStr(h["Host"]), yStr(h["host"]))
			}
		}
	case "http", "h2":
		return nil, errors.New("транспорт http/h2 удалён в Xray 26")
	}
	if alpn := yList(m["alpn"]); len(alpn) > 0 {
		var parts []string
		for _, a := range alpn {
			if s := yStr(a); s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			params["alpn"] = strings.Join(parts, ",")
		}
	}
	if fp := yStr(m["client-fingerprint"]); fp != "" {
		params["fp"] = fp
	}
	if ro := yMap(m["reality-opts"]); ro != nil {
		params["security"] = "reality"
		params["pbk"] = yStr(ro["public-key"])
		params["sid"] = yStr(ro["short-id"])
		if spx := yStr(ro["spider-x"]); spx != "" {
			params["spx"] = spx
		}
		params["sni"] = firstNonEmpty(yStr(m["servername"]), yStr(m["sni"]), yStr(m["server-name"]), defaultSNI, server)
		if params["fp"] == "" {
			params["fp"] = "chrome"
		}
	} else if yBool(m, "tls") {
		params["security"] = "tls"
		params["sni"] = firstNonEmpty(yStr(m["servername"]), yStr(m["sni"]), yStr(m["server-name"]), defaultSNI, params["host"])
	}
	return params, nil
}

func clashVLESS(m map[string]any, name, server string, port int) (Entry, bool, string) {
	id := strings.TrimSpace(yStr(m["uuid"]))
	if id == "" {
		return Entry{}, false, name + ": нет uuid"
	}
	params, err := clashStreamParams(m, server, yStr(m["servername"]))
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	stream, err := buildStream(params, "none", server)
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	settings := map[string]any{"address": server, "port": port, "id": id, "encryption": "none"}
	if enc := strings.TrimSpace(yStr(m["encryption"])); enc != "" {
		settings["encryption"] = enc
	}
	if flow := strings.TrimSpace(yStr(m["flow"])); flow == "xtls-rprx-vision" || flow == "xtls-rprx-vision-udp443" {
		settings["flow"] = flow
	}
	if pe := strings.TrimSpace(yStr(m["packet-encoding"])); pe != "" {
		settings["packetEncoding"] = pe
	}
	outbound := map[string]any{"tag": "proxy", "protocol": "vless", "settings": settings, "streamSettings": stream}
	return clashEntry(map[string]any{"outbounds": []any{outbound}}, outbound, firstNonEmpty(name, net.JoinHostPort(server, strconv.Itoa(port))))
}

func clashVMess(m map[string]any, name, server string, port int) (Entry, bool, string) {
	id := strings.TrimSpace(yStr(m["uuid"]))
	if id == "" {
		return Entry{}, false, name + ": нет uuid"
	}
	params, err := clashStreamParams(m, server, yStr(m["servername"]))
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	stream, err := buildStream(params, "none", server)
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	cipher := strings.TrimSpace(yStr(m["cipher"]))
	if cipher == "" {
		cipher = "auto"
	}
	settings := map[string]any{"address": server, "port": port, "id": id, "security": cipher}
	if aid := yInt(m["alterId"]); aid > 0 {
		settings["alterId"] = aid
	}
	outbound := map[string]any{"tag": "proxy", "protocol": "vmess", "settings": settings, "streamSettings": stream}
	return clashEntry(map[string]any{"outbounds": []any{outbound}}, outbound, firstNonEmpty(name, net.JoinHostPort(server, strconv.Itoa(port))))
}

func clashTrojan(m map[string]any, name, server string, port int) (Entry, bool, string) {
	password := strings.TrimSpace(yStr(m["password"]))
	if password == "" {
		return Entry{}, false, name + ": нет пароля"
	}
	params, err := clashStreamParams(m, server, yStr(m["sni"]))
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	// Trojan всегда поверх TLS, если не указан reality.
	if _, ok := params["security"]; !ok {
		params["security"] = "tls"
		params["sni"] = firstNonEmpty(yStr(m["sni"]), yStr(m["servername"]), yStr(m["server-name"]), params["host"], server)
	}
	stream, err := buildStream(params, "tls", server)
	if err != nil {
		return Entry{}, false, name + ": " + err.Error()
	}
	settings := map[string]any{"address": server, "port": port, "password": password}
	if flow := strings.TrimSpace(yStr(m["flow"])); flow == "xtls-rprx-vision" || flow == "xtls-rprx-vision-udp443" {
		settings["flow"] = flow
	}
	outbound := map[string]any{"tag": "proxy", "protocol": "trojan", "settings": settings, "streamSettings": stream}
	return clashEntry(map[string]any{"outbounds": []any{outbound}}, outbound, firstNonEmpty(name, net.JoinHostPort(server, strconv.Itoa(port))))
}

func clashSS(m map[string]any, name, server string, port int) (Entry, bool, string) {
	if plugin := strings.TrimSpace(yStr(m["plugin"])); plugin != "" {
		return Entry{}, false, name + ": плагины Shadowsocks (" + plugin + ") не поддерживаются Xray"
	}
	cipher := strings.TrimSpace(yStr(m["cipher"]))
	password := yStr(m["password"])
	if cipher == "" || password == "" {
		return Entry{}, false, name + ": нет cipher/password"
	}
	outbound := map[string]any{
		"tag": "proxy", "protocol": "shadowsocks",
		"settings": map[string]any{"address": server, "port": port, "method": cipher, "password": password},
	}
	return clashEntry(map[string]any{"outbounds": []any{outbound}}, outbound, firstNonEmpty(name, net.JoinHostPort(server, strconv.Itoa(port))))
}

func clashEntry(cfg, ob map[string]any, name string) (Entry, bool, string) {
	e, ok := entryFromOutbound(cfg, ob, name)
	if !ok {
		return Entry{}, false, name + ": не удалось определить адрес сервера"
	}
	return e, true, ""
}
