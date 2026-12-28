package profiles

import (
	"net/netip"
	"strings"
)

// NormalizeHostMasks приводит маски хостов к виду example.com или *.example.com.
// Возвращает очищенный список и список некорректных значений.
func NormalizeHostMasks(in []string) (masks []string, invalid []string) {
	seen := map[string]bool{}
	for _, raw := range in {
		m := strings.TrimSpace(strings.ToLower(raw))
		if m == "" {
			continue
		}
		if i := strings.Index(m, "://"); i >= 0 {
			m = m[i+3:]
		}
		if i := strings.IndexAny(m, "/?#"); i >= 0 {
			m = m[:i]
		}
		// Порт после хоста (example.com:443), но не трогаем IPv6.
		if i := strings.LastIndex(m, ":"); i > 0 && !strings.Contains(m[i+1:], ":") {
			m = m[:i]
		}
		m = strings.TrimSuffix(m, ".")
		m = strings.TrimPrefix(m, ".")
		wildcard := false
		host := m
		if strings.HasPrefix(m, "*.") {
			wildcard = true
			host = m[2:]
		}
		if !validHostMaskHost(host) {
			invalid = append(invalid, raw)
			continue
		}
		norm := host
		if wildcard {
			norm = "*." + host
		}
		if !seen[norm] {
			seen[norm] = true
			masks = append(masks, norm)
		}
	}
	return masks, invalid
}

func validHostMaskHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			return false
		}
	}
	return true
}

// HostMaskBase — домен для DNS-запроса: *.example.com -> example.com.
func HostMaskBase(mask string) string {
	m := strings.ToLower(strings.TrimSpace(mask))
	if strings.HasPrefix(m, "*.") {
		return m[2:]
	}
	return m
}

// MatchHostMask проверяет, подходит ли хост под маску. Маска *.example.com
// покрывает сам домен и все его поддомены.
func MatchHostMask(mask, host string) bool {
	m := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(mask), "."))
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if strings.HasPrefix(m, "*.") {
		base := m[2:]
		return h == base || strings.HasSuffix(h, "."+base)
	}
	return h == m
}
