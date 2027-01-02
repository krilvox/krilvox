package supervisor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"krilvox/internal/applog"
	"krilvox/internal/model"
)

const speedtestBase = "https://speed.cloudflare.com"

// RunSpeedTest запускает тест скорости интернета (Cloudflare) в фоне.
func (s *Supervisor) RunSpeedTest() {
	s.do(func() {
		if s.state.SpeedTest.Running {
			return
		}
		s.state.SpeedTest = model.SpeedTestView{Running: true, Stage: "ping"}
		s.publish()
		applog.Go("speedtest", s.runSpeedTest)
	})
}

func (s *Supervisor) speedtestUpdate(fn func(*model.SpeedTestView)) {
	s.do(func() {
		fn(&s.state.SpeedTest)
		s.publish()
	})
}

func (s *Supervisor) runSpeedTest() {
	client := &http.Client{Timeout: 30 * time.Second}
	fail := func(err error) {
		s.speedtestUpdate(func(v *model.SpeedTestView) {
			v.Running = false
			v.Stage = "error"
			v.Error = err.Error()
		})
		s.logLater("warn", "speedtest: "+err.Error())
	}

	// 1. Задержка: несколько коротких запросов к серверу теста.
	var total time.Duration
	pings := 0
	for i := 0; i < 4; i++ {
		start := time.Now()
		req, _ := http.NewRequest("GET", speedtestBase+"/__down?bytes=0", nil)
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode < 400 {
				total += time.Since(start)
				pings++
			}
		}
	}
	if pings == 0 {
		fail(fmt.Errorf("сервер теста недоступен"))
		return
	}
	pingMs := int((total / time.Duration(pings)).Milliseconds())
	if pingMs < 1 {
		pingMs = 1
	}
	s.speedtestUpdate(func(v *model.SpeedTestView) {
		v.PingMs = pingMs
		v.Stage = "download"
		v.Progress = 0
	})

	// 2. Загрузка: 20 МБ, считаем скорость по мере чтения.
	const downBytes = 20 << 20
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/__down?bytes=%d", speedtestBase, downBytes), nil)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		fail(err)
		return
	}
	var readBytes atomic.Int64
	buf := make([]byte, 64*1024)
	lastUpd := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			readBytes.Add(int64(n))
			if time.Since(lastUpd) > 150*time.Millisecond {
				lastUpd = time.Now()
				p := float64(readBytes.Load()) / float64(downBytes)
				if p > 1 {
					p = 1
				}
				s.speedtestUpdate(func(v *model.SpeedTestView) { v.Progress = p })
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = resp.Body.Close()
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 || readBytes.Load() < 64*1024 {
		fail(fmt.Errorf("не удалось измерить скорость загрузки"))
		return
	}
	downMbps := float64(readBytes.Load()) * 8 / elapsed / 1e6
	s.speedtestUpdate(func(v *model.SpeedTestView) {
		v.DownloadMbps = downMbps
		v.Progress = 1
		v.Stage = "upload"
	})

	// 3. Отдача: 4 МБ на /__up. На медленном канале (например, через Tor)
	// запрос может не успеть полностью отправиться к дедлайну — тогда скорость
	// считаем по уже отправленным байтам, а не роняем тест.
	const upBytes = 4 << 20
	upCtx, upCancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer upCancel()
	payload := make([]byte, upBytes)
	for i := range payload {
		payload[i] = byte(i*31 + 7)
	}
	pr := &progressReader{r: bytes.NewReader(payload), total: upBytes, onProgress: func(p float64) {
		s.speedtestUpdate(func(v *model.SpeedTestView) { v.Progress = p })
	}}
	ureq, _ := http.NewRequestWithContext(upCtx, "POST", speedtestBase+"/__up", pr)
	ureq.Header.Set("Content-Type", "application/octet-stream")
	ureq.ContentLength = upBytes
	ustart := time.Now()
	uresp, err := client.Do(ureq)
	uelapsed := time.Since(ustart).Seconds()
	sent := pr.Sent()
	if err != nil {
		if upCtx.Err() != context.DeadlineExceeded || sent < 128<<10 || uelapsed <= 0 {
			fail(err)
			return
		}
	} else {
		_, _ = io.Copy(io.Discard, uresp.Body)
		_ = uresp.Body.Close()
		if uresp.StatusCode >= 400 || uelapsed <= 0 {
			fail(fmt.Errorf("не удалось измерить скорость отдачи"))
			return
		}
		sent = upBytes
	}
	upMbps := float64(sent) * 8 / uelapsed / 1e6
	s.speedtestUpdate(func(v *model.SpeedTestView) {
		v.UploadMbps = upMbps
		v.Progress = 1
		v.Running = false
		v.Stage = "done"
		v.Error = ""
	})
	s.logLater("info", fmt.Sprintf("speedtest: ping %d мс, загрузка %.1f Мбит/с, отдача %.1f Мбит/с", pingMs, downMbps, upMbps))
}

type progressReader struct {
	r          io.Reader
	total      int64
	read       atomic.Int64
	lastReport time.Time
	onProgress func(float64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		total := p.read.Add(int64(n))
		if time.Since(p.lastReport) > 120*time.Millisecond {
			p.lastReport = time.Now()
			f := float64(total) / float64(p.total)
			if f > 1 {
				f = 1
			}
			p.onProgress(f)
		}
	}
	return n, err
}

func (p *progressReader) Sent() int64 { return p.read.Load() }
