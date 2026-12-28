package supervisor

import (
	"net"
	"strconv"
	"sync"
	"time"
)

// latencyTarget — адрес сервера профиля для измерения задержки.
type latencyTarget struct {
	id   string
	host string
	port int
}

// probeLatencies измеряет TCP-задержку до серверов профилей в фоне.
// Результат (мс, 0 — недоступен) сохраняется в s.latencies через цикл супервизора.
func (s *Supervisor) probeLatencies() {
	var targets []latencyTarget
	for _, p := range s.profiles {
		d := profileDetails(p, 0)
		var host string
		port := 0
		if d.Xray != nil && d.Xray.Server != "" && d.Xray.Port > 0 {
			host, port = d.Xray.Server, d.Xray.Port
		} else if d.Peer != nil && d.Peer.Endpoint != "" {
			host, port = splitHostPortLenient(d.Peer.Endpoint)
		}
		if host == "" || port <= 0 {
			continue
		}
		targets = append(targets, latencyTarget{id: p.Meta.ID, host: host, port: port})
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
				ms := probeTCP(t.host, t.port)
				s.do(func() {
					if ms > 0 {
						s.latencies[t.id] = ms
					} else {
						delete(s.latencies, t.id)
					}
				})
			}(t)
		}
		wg.Wait()
		s.do(func() { s.refreshView() })
	}()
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
