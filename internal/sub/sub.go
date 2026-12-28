// Package sub разбирает подписки Xray (формат Happ/панелей): share-ссылки
// vless://, vmess://, trojan://, ss:// в открытом или base64-виде, либо JSON.
package sub

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

const maxEntries = 500

type Entry struct {
	Key      string
	Name     string
	URI      string
	Protocol string
	Server   string
	Config   map[string]any
}

func IsShareURI(text string) bool {
	t := strings.TrimSpace(strings.ToLower(text))
	for _, p := range []string{"vless://", "vmess://", "trojan://", "ss://"} {
		if strings.HasPrefix(t, p) && len(t) > len(p) {
			return true
		}
	}
	return false
}

func URIToConfig(uri string) (map[string]any, error) {
	e, err := parseURI(uri)
	if err != nil {
		return nil, err
	}
	return e.Config, nil
}

func ParseSubscription(body string) ([]Entry, error) {
	text := strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	if text == "" {
		return nil, errors.New("пустой ответ подписки")
	}
	entries, err := parseContent(text, true)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("в подписке не найдено серверов (vless://, vmess://, trojan://, ss://, Xray JSON или Clash YAML)")
	}
	entries = finalize(entries)
	if msg := subscriptionErrorMessage(entries); msg != "" {
		return nil, errors.New(msg)
	}
	return entries, nil
}

// parseContent определяет формат ответа: Xray JSON (объект/массив/sing-box),
// Clash/Mihomo YAML, список ссылок или base64 от всего перечисленного.
func parseContent(text string, allowBase64 bool) ([]Entry, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v any
		if json.Unmarshal([]byte(trimmed), &v) == nil {
			return entriesFromJSON(v)
		}
	}
	if isClashYAML(trimmed) {
		return parseClashYAML(trimmed)
	}
	var entries []Entry
	skipped := 0
	collectLines(trimmed, &entries, &skipped)
	if len(entries) > 0 {
		return entries, nil
	}
	if allowBase64 {
		if decoded, ok := decodeBase64Text(trimmed); ok {
			return parseContent(decoded, false)
		}
	}
	if skipped > 0 {
		if msg := stubMessageFromText(trimmed); msg != "" {
			return nil, errors.New("подписка вернула сообщение: " + msg)
		}
		return nil, fmt.Errorf("не удалось разобрать ссылки подписки (пропущено %d)", skipped)
	}
	return nil, nil
}

// stubMessageFromText ищет в строках-ссылках заглушки панелей, даже если сами
// ссылки отброшены как неподдерживаемые Xray (например, vless без TLS на 0.0.0.0:1).
func stubMessageFromText(text string) string {
	phrases := []string{
		"не поддерживается", "переустановите приложение", "используйте другое",
		"недействительн", "устарел", "not supported", "expired", "invalid link",
	}
	matched, total := 0, 0
	var names []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.Contains(line, "://") {
			continue
		}
		total++
		name := ""
		if i := strings.Index(line, "#"); i >= 0 {
			name = strings.TrimSpace(percentDecode(line[i+1:], false))
		}
		low := strings.ToLower(name)
		hit := strings.Contains(line, "@0.0.0.0:1") || strings.Contains(line, "@0.0.0.0:0")
		for _, p := range phrases {
			if strings.Contains(low, p) {
				hit = true
				break
			}
		}
		if hit {
			matched++
			if name != "" && !containsString(names, name) {
				names = append(names, name)
			}
		}
	}
	if matched > 0 && matched == total {
		msg := strings.Join(names, " ")
		if msg == "" {
			msg = "сервер вернул заглушку вместо списка серверов"
		}
		return msg
	}
	return ""
}

// subscriptionErrorMessage распознаёт ответы-заглушки панелей вместо серверов
// («Приложение не поддерживается», «Ссылка недействительна» и т.п.).
func subscriptionErrorMessage(entries []Entry) string {
	phrases := []string{
		"не поддерживается", "переустановите приложение", "используйте другое",
		"недействительн", "устарел", "not supported", "expired", "invalid link",
	}
	bad := 0
	var names []string
	for _, e := range entries {
		low := strings.ToLower(e.Name)
		hit := e.Server == "0.0.0.0:1" || e.Server == "0.0.0.0:0"
		for _, p := range phrases {
			if strings.Contains(low, p) {
				hit = true
				break
			}
		}
		if hit {
			bad++
			if e.Name != "" && !containsString(names, e.Name) {
				names = append(names, e.Name)
			}
		}
	}
	if bad > 0 && bad == len(entries) {
		msg := strings.Join(names, " ")
		if msg == "" {
			msg = "сервер вернул заглушку вместо списка серверов"
		}
		return "подписка вернула сообщение: " + msg
	}
	return ""
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func finalize(entries []Entry) []Entry {
	seen := map[string]int{}
	for i := range entries {
		base := entries[i].Protocol + "|" + entries[i].Server + "|" + entries[i].Name
		seen[base]++
		if seen[base] == 1 {
			entries[i].Key = base
		} else {
			entries[i].Key = fmt.Sprintf("%s#%d", base, seen[base])
		}
	}
	return entries
}

func collectLines(text string, entries *[]Entry, skipped *int) {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "-"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if len(*entries) >= maxEntries {
			break
		}
		if !IsShareURI(line) {
			if strings.Contains(line, "://") {
				*skipped++
			}
			continue
		}
		e, err := parseURI(line)
		if err != nil {
			*skipped++
			continue
		}
		if !supportedByXray(e.Config) {
			*skipped++
			continue
		}
		*entries = append(*entries, e)
	}
}

func decodeBase64Text(text string) (string, bool) {
	b, ok := b64decode(text)
	if !ok {
		return "", false
	}
	dec := strings.TrimSpace(string(b))
	if strings.Contains(dec, "://") || strings.HasPrefix(dec, "{") || strings.HasPrefix(dec, "[") || isClashYAML(dec) {
		return dec, true
	}
	return "", false
}

func isSingBoxConfig(cfg map[string]any) bool {
	arr, _ := cfg["outbounds"].([]any)
	if len(arr) == 0 {
		return false
	}
	withType := 0
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		_, hasProtocol := o["protocol"]
		_, hasType := o["type"]
		if hasType && !hasProtocol {
			withType++
		}
	}
	return withType == len(arr)
}

func entriesFromJSON(v any) ([]Entry, error) {
	switch t := v.(type) {
	case map[string]any:
		if isSingBoxConfig(t) {
			return nil, errors.New("подписка в формате sing-box JSON не поддерживается: нужен список ссылок, Xray JSON или Clash YAML")
		}
		if _, ok := t["outbounds"].([]any); ok {
			if entries := entriesFromConfig(t); len(entries) > 0 {
				return entries, nil
			}
			return nil, errors.New("в JSON-подписке нет проксирующего outbound")
		}
		return nil, nil
	case []any:
		var out []Entry
		sawOutbounds, sawSingBox := false, false
		for _, it := range t {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if isSingBoxConfig(m) {
				sawSingBox = true
				continue
			}
			if _, ok := m["outbounds"]; ok {
				sawOutbounds = true
				out = append(out, entriesFromConfig(m)...)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		if sawOutbounds && !sawSingBox {
			return nil, errors.New("в JSON-массиве подписки нет проксирующих outbound")
		}
		if sawSingBox {
			return nil, errors.New("подписка в формате sing-box JSON не поддерживается: нужен список ссылок, Xray JSON или Clash YAML")
		}
		return nil, nil
	}
	return nil, nil
}

func isDirectProto(p string) bool {
	switch p {
	case "freedom", "blackhole", "dns", "loopback", "selector", "urltest":
		return true
	}
	return false
}

// entriesFromConfig превращает один Xray-конфиг в один сервер. Полный конфиг
// сохраняется как есть (балансировщики, fallback, DNS и правила маршрутизации
// Happ/Incy остаются рабочими), а для подписи берётся remarks и первый
// проксирующий outbound.
func entriesFromConfig(cfg map[string]any) []Entry {
	nameHint, _ := cfg["remarks"].(string)
	arr, _ := cfg["outbounds"].([]any)
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		p, _ := o["protocol"].(string)
		if p == "" || isDirectProto(p) {
			continue
		}
		if e, ok := entryFromOutbound(cfg, o, nameHint); ok {
			return []Entry{e}
		}
		return nil
	}
	return nil
}

func entryFromOutbound(cfg map[string]any, proxy map[string]any, nameHint string) (Entry, bool) {
	proto, _ := proxy["protocol"].(string)
	host, port, ok := outboundEndpoint(proxy)
	if !ok {
		return Entry{}, false
	}
	server := net.JoinHostPort(host, strconv.Itoa(port))
	name := strings.TrimSpace(nameHint)
	if name == "" {
		if tag, _ := proxy["tag"].(string); tag != "" {
			name = tag
		}
	}
	if name == "" {
		name = server
	}
	return Entry{Name: name, Protocol: proto, Server: server, Config: cfg}, true
}

func outboundEndpoint(ob map[string]any) (string, int, bool) {
	settings, _ := ob["settings"].(map[string]any)
	if settings == nil {
		return "", 0, false
	}
	var candidates []map[string]any
	for _, key := range []string{"vnext", "servers"} {
		if list, ok := settings[key].([]any); ok {
			for _, it := range list {
				if m, ok := it.(map[string]any); ok {
					candidates = append(candidates, m)
				}
			}
		}
	}
	candidates = append(candidates, settings)
	for _, c := range candidates {
		host, _ := c["address"].(string)
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}
		port := yInt(c["port"])
		if port != 0 {
			return host, port, true
		}
	}
	return "", 0, false
}

type uriParts struct {
	userinfo string
	host     string
	port     int
	params   map[string]string
	name     string
}

func parseURI(uri string) (Entry, error) {
	uri = strings.TrimSpace(uri)
	lower := strings.ToLower(uri)
	switch {
	case strings.HasPrefix(lower, "vless://"):
		return parseVLESS(uri, uri[8:])
	case strings.HasPrefix(lower, "vmess://"):
		return parseVMess(uri, uri[8:])
	case strings.HasPrefix(lower, "trojan://"):
		return parseTrojan(uri, uri[9:])
	case strings.HasPrefix(lower, "ss://"):
		return parseSS(uri, uri[5:])
	}
	return Entry{}, errors.New("неподдерживаемая схема ссылки")
}

func splitURI(rest string, defaultPort int) (uriParts, error) {
	body, fragment := rest, ""
	if i := strings.Index(rest, "#"); i >= 0 {
		body, fragment = rest[:i], rest[i+1:]
	}
	name := strings.TrimSpace(percentDecode(fragment, false))
	authority, query := body, ""
	if i := strings.Index(body, "?"); i >= 0 {
		authority, query = body[:i], body[i+1:]
	}
	params := parseQuery(query)
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return uriParts{}, errors.New("в ссылке нет @host:port")
	}
	host, port, err := splitHostPort(authority[at+1:], defaultPort)
	if err != nil {
		return uriParts{}, err
	}
	return uriParts{userinfo: authority[:at], host: host, port: port, params: params, name: name}, nil
}

func splitHostPort(input string, defaultPort int) (string, int, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", 0, errors.New("пустой адрес сервера")
	}
	host := input
	port := defaultPort
	if strings.HasPrefix(input, "[") {
		end := strings.Index(input, "]")
		if end < 0 {
			return "", 0, errors.New("некорректный IPv6-адрес")
		}
		host = input[1:end]
		tail := strings.TrimPrefix(input[end+1:], ":")
		if tail != "" {
			p, err := strconv.Atoi(tail)
			if err != nil || p < 0 || p > 65535 {
				return "", 0, fmt.Errorf("некорректный порт: %s", tail)
			}
			port = p
		}
	} else if i := strings.LastIndex(input, ":"); i >= 0 && !strings.Contains(input[:i], ":") {
		host = input[:i]
		p, err := strconv.Atoi(input[i+1:])
		if err != nil || p < 0 || p > 65535 {
			return "", 0, fmt.Errorf("некорректный порт: %s", input[i+1:])
		}
		port = p
	}
	if host == "" || port <= 0 {
		return "", 0, errors.New("некорректный адрес или порт сервера")
	}
	return host, port, nil
}

func parseQuery(q string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(q, "&") {
		if pair == "" {
			continue
		}
		k, v := pair, ""
		if i := strings.Index(pair, "="); i >= 0 {
			k, v = pair[:i], pair[i+1:]
		}
		k = strings.TrimSpace(percentDecode(k, true))
		if k == "" {
			continue
		}
		out[k] = percentDecode(v, true)
	}
	return out
}

func percentDecode(in string, plusAsSpace bool) string {
	var out []byte
	b := []byte(in)
	for i := 0; i < len(b); {
		switch {
		case b[i] == '%' && i+2 < len(b) && hexVal(b[i+1]) >= 0 && hexVal(b[i+2]) >= 0:
			out = append(out, byte(hexVal(b[i+1])<<4|hexVal(b[i+2])))
			i += 3
		case b[i] == '+' && plusAsSpace:
			out = append(out, ' ')
			i++
		default:
			out = append(out, b[i])
			i++
		}
	}
	return string(out)
}

func hexVal(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	}
	return -1
}

func b64decode(input string) ([]byte, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, input)
	cleaned = strings.TrimRight(cleaned, "=")
	if cleaned == "" {
		return nil, false
	}
	if b, err := base64.RawStdEncoding.DecodeString(cleaned); err == nil {
		return b, true
	}
	if b, err := base64.RawURLEncoding.DecodeString(cleaned); err == nil {
		return b, true
	}
	return nil, false
}

func parseVLESS(uri, rest string) (Entry, error) {
	p, err := splitURI(rest, 443)
	if err != nil {
		return Entry{}, err
	}
	id := percentDecode(p.userinfo, false)
	if id == "" {
		return Entry{}, errors.New("vless: пустой id")
	}
	stream, err := buildStream(p.params, "none", p.host)
	if err != nil {
		return Entry{}, err
	}
	settings := map[string]any{"address": p.host, "port": p.port, "id": id, "encryption": "none"}
	if enc := strings.TrimSpace(p.params["encryption"]); enc != "" {
		settings["encryption"] = enc
	}
	if flow := strings.TrimSpace(p.params["flow"]); flow == "xtls-rprx-vision" || flow == "xtls-rprx-vision-udp443" {
		settings["flow"] = flow
	}
	outbound := map[string]any{"tag": "proxy", "protocol": "vless", "settings": settings, "streamSettings": stream}
	return makeEntry(uri, p.name, p.host, p.port, "vless", outbound), nil
}

func parseTrojan(uri, rest string) (Entry, error) {
	p, err := splitURI(rest, 443)
	if err != nil {
		return Entry{}, err
	}
	password := percentDecode(p.userinfo, false)
	if password == "" {
		return Entry{}, errors.New("trojan: пустой пароль")
	}
	stream, err := buildStream(p.params, "tls", p.host)
	if err != nil {
		return Entry{}, err
	}
	outbound := map[string]any{
		"tag": "proxy", "protocol": "trojan",
		"settings":       map[string]any{"address": p.host, "port": p.port, "password": password},
		"streamSettings": stream,
	}
	return makeEntry(uri, p.name, p.host, p.port, "trojan", outbound), nil
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

func parseVMess(uri, rest string) (Entry, error) {
	b, ok := b64decode(strings.TrimSpace(rest))
	if !ok {
		return Entry{}, errors.New("vmess: некорректный base64")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return Entry{}, fmt.Errorf("vmess: некорректный JSON (%v)", err)
	}
	host := strField(m, "add")
	if host == "" {
		return Entry{}, errors.New("vmess: нет поля add")
	}
	port, _ := strconv.Atoi(strings.TrimSpace(strField(m, "port")))
	if port <= 0 || port > 65535 {
		return Entry{}, errors.New("vmess: нет поля port")
	}
	id := strField(m, "id")
	if id == "" {
		return Entry{}, errors.New("vmess: нет поля id")
	}
	name := strField(m, "ps")
	netw := strField(m, "net")
	if netw == "" {
		netw = "tcp"
	}
	params := map[string]string{"type": netw}
	if h := strField(m, "host"); h != "" {
		params["host"] = h
	}
	if path := strField(m, "path"); path != "" {
		params["path"] = path
	}
	if ht := strField(m, "type"); ht != "" {
		params["headerType"] = ht
	}
	if strings.EqualFold(strField(m, "tls"), "tls") {
		params["security"] = "tls"
	}
	for _, k := range []string{"sni", "alpn", "fp"} {
		if v := strField(m, k); v != "" {
			params[k] = v
		}
	}
	stream, err := buildStream(params, "none", host)
	if err != nil {
		return Entry{}, err
	}
	scy := strField(m, "scy")
	if scy == "" {
		scy = "auto"
	}
	outbound := map[string]any{
		"tag": "proxy", "protocol": "vmess",
		"settings":       map[string]any{"address": host, "port": port, "id": id, "security": scy},
		"streamSettings": stream,
	}
	return makeEntry(uri, name, host, port, "vmess", outbound), nil
}

func parseSS(uri, rest string) (Entry, error) {
	body, fragment := rest, ""
	if i := strings.Index(rest, "#"); i >= 0 {
		body, fragment = rest[:i], rest[i+1:]
	}
	name := strings.TrimSpace(percentDecode(fragment, false))
	main, query := body, ""
	if i := strings.Index(body, "?"); i >= 0 {
		main, query = body[:i], body[i+1:]
	}
	params := parseQuery(query)
	if params["plugin"] != "" {
		return Entry{}, errors.New("ss: плагины Shadowsocks (obfs/v2ray-plugin) не поддерживаются")
	}
	var creds, hostport string
	if at := strings.LastIndex(main, "@"); at >= 0 {
		decoded := percentDecode(main[:at], false)
		if strings.Contains(decoded, ":") {
			creds = decoded
		} else {
			b, ok := b64decode(decoded)
			if !ok {
				return Entry{}, errors.New("ss: некорректный userinfo")
			}
			creds = string(b)
		}
		hostport = main[at+1:]
	} else {
		b, ok := b64decode(main)
		if !ok {
			return Entry{}, errors.New("ss: некорректный base64")
		}
		text := string(b)
		at := strings.LastIndex(text, "@")
		if at < 0 {
			return Entry{}, errors.New("ss: нет @host:port")
		}
		creds, hostport = text[:at], text[at+1:]
	}
	ci := strings.Index(creds, ":")
	if ci < 0 {
		return Entry{}, errors.New("ss: нет method:password")
	}
	method, password := creds[:ci], creds[ci+1:]
	host, port, err := splitHostPort(hostport, 8388)
	if err != nil {
		return Entry{}, err
	}
	outbound := map[string]any{
		"tag": "proxy", "protocol": "shadowsocks",
		"settings": map[string]any{"address": host, "port": port, "method": method, "password": password},
	}
	if _, ok := params["type"]; ok {
		stream, err := buildStream(params, "none", host)
		if err == nil {
			outbound["streamSettings"] = stream
		}
	} else if _, ok := params["security"]; ok {
		stream, err := buildStream(params, "none", host)
		if err == nil {
			outbound["streamSettings"] = stream
		}
	}
	return makeEntry(uri, name, host, port, "shadowsocks", outbound), nil
}

func makeEntry(uri, name, host string, port int, protocol string, outbound map[string]any) Entry {
	server := net.JoinHostPort(host, strconv.Itoa(port))
	name = strings.TrimSpace(name)
	if name == "" {
		name = server
	}
	return Entry{
		Name: name, URI: uri, Protocol: protocol, Server: server,
		Config: map[string]any{"outbounds": []any{outbound}},
	}
}

func buildStream(params map[string]string, defaultSecurity, serverHost string) (map[string]any, error) {
	stream := map[string]any{}
	netRaw := strings.ToLower(strings.TrimSpace(firstNonEmpty(params["type"], params["net"])))
	if netRaw == "" {
		netRaw = "tcp"
	}
	var network string
	switch netRaw {
	case "tcp", "raw":
		network = "raw"
	case "ws", "websocket":
		network = "ws"
	case "grpc", "gun":
		network = "grpc"
	case "httpupgrade":
		network = "httpupgrade"
	case "xhttp", "splithttp":
		network = "xhttp"
	case "kcp", "mkcp":
		network = "kcp"
	default:
		return nil, fmt.Errorf("транспорт «%s» не поддерживается Xray 26", netRaw)
	}
	stream["network"] = network
	host := strings.TrimSpace(params["host"])
	path := strings.TrimSpace(params["path"])
	if path == "" {
		path = "/"
	}
	switch network {
	case "ws":
		ws := map[string]any{"path": path}
		if host != "" {
			ws["host"] = host
		}
		stream["wsSettings"] = ws
	case "grpc":
		svc := strings.TrimSpace(params["serviceName"])
		if svc == "" {
			svc = strings.TrimSpace(params["path"])
		}
		g := map[string]any{"serviceName": svc}
		if params["mode"] == "multi" {
			g["multiMode"] = true
		}
		if host != "" {
			g["authority"] = host
		}
		stream["grpcSettings"] = g
	case "httpupgrade":
		h := map[string]any{"path": path}
		if host != "" {
			h["host"] = host
		}
		stream["httpupgradeSettings"] = h
	case "xhttp":
		mode := strings.TrimSpace(params["mode"])
		if mode == "" {
			mode = "auto"
		}
		x := map[string]any{"path": path, "mode": mode}
		if host != "" {
			x["host"] = host
		}
		stream["xhttpSettings"] = x
	case "kcp":
		ht := strings.TrimSpace(params["headerType"])
		if ht == "" {
			ht = "none"
		}
		k := map[string]any{"header": map[string]any{"type": ht}}
		if seed := params["seed"]; seed != "" {
			k["seed"] = seed
		}
		stream["kcpSettings"] = k
	case "raw":
		if strings.EqualFold(params["headerType"], "http") {
			headers := map[string]any{}
			if host != "" {
				headers["Host"] = []any{host}
			}
			stream["rawSettings"] = map[string]any{
				"header": map[string]any{
					"type": "http",
					"request": map[string]any{
						"path":    []any{path},
						"headers": headers,
					},
				},
			}
		}
	}
	security := strings.ToLower(strings.TrimSpace(params["security"]))
	if security == "" {
		security = defaultSecurity
	}
	switch security {
	case "", "none":
	case "tls":
		tls := map[string]any{}
		sni := firstNonEmpty(strings.TrimSpace(params["sni"]), strings.TrimSpace(params["peer"]), host)
		if sni != "" {
			tls["serverName"] = sni
		}
		fp := firstNonEmpty(strings.TrimSpace(params["fp"]), strings.TrimSpace(params["fingerprint"]))
		if fp != "" {
			tls["fingerprint"] = fp
		}
		if alpn := strings.TrimSpace(params["alpn"]); alpn != "" {
			var list []any
			for _, part := range strings.Split(alpn, ",") {
				if s := strings.TrimSpace(part); s != "" {
					list = append(list, s)
				}
			}
			if len(list) > 0 {
				tls["alpn"] = list
			}
		}
		stream["security"] = "tls"
		stream["tlsSettings"] = tls
	case "reality":
		pbk := firstNonEmpty(strings.TrimSpace(params["pbk"]), strings.TrimSpace(params["publicKey"]))
		if pbk == "" {
			return nil, errors.New("reality: нет publicKey (pbk)")
		}
		sni := firstNonEmpty(strings.TrimSpace(params["sni"]), strings.TrimSpace(params["peer"]), host, serverHost)
		r := map[string]any{"serverName": sni, "publicKey": pbk, "shortId": params["sid"]}
		fp := strings.TrimSpace(params["fp"])
		if fp == "" {
			fp = "chrome"
		}
		r["fingerprint"] = fp
		spx := strings.TrimSpace(params["spx"])
		if spx == "" {
			spx = "/"
		}
		r["spiderX"] = spx
		stream["security"] = "reality"
		stream["realitySettings"] = r
	default:
		return nil, fmt.Errorf("security «%s» не поддерживается", security)
	}
	return stream, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// SortedKeys — стабильные ключи для отладки.
func SortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}


// supportedByXray отсеивает серверы, которые Xray 26 откажется запускать:
// VLESS без TLS/Reality/шифрования и устаревшие шифры Shadowsocks.
func supportedByXray(cfg map[string]any) bool {
	arr, _ := cfg["outbounds"].([]any)
	for _, it := range arr {
		o, _ := it.(map[string]any)
		if o == nil {
			continue
		}
		proto, _ := o["protocol"].(string)
		settings, _ := o["settings"].(map[string]any)
		stream, _ := o["streamSettings"].(map[string]any)
		security := ""
		if stream != nil {
			security, _ = stream["security"].(string)
		}
		switch proto {
		case "vless":
			if security != "tls" && security != "reality" {
				enc, _ := settings["encryption"].(string)
				if enc == "" || strings.EqualFold(enc, "none") {
					return false
				}
			}
		case "shadowsocks":
			method, _ := settings["method"].(string)
			if method != "" && !supportedSSCipher(method) {
				return false
			}
		}
	}
	return true
}

func supportedSSCipher(method string) bool {
	switch strings.ToLower(method) {
	case "aes-128-gcm", "aes-192-gcm", "aes-256-gcm",
		"chacha20-ietf-poly1305", "xchacha20-ietf-poly1305",
		"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305",
		"none", "plain":
		return true
	}
	return false
}
