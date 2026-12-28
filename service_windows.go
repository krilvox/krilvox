//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"

	"krilvox/internal/awgtunnel"
)

// runTunnelService — режим службы SCM: аргументы configPath tunnelName logPath.
func runTunnelService(args []string) int {
	if len(args) < 3 {
		return 2
	}
	confPath, tunnelName, logPath := args[0], args[1], args[2]
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	appendLog := func(msg string) {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.WriteString(msg + "\n")
			_ = f.Close()
		}
	}
	log.SetOutput(logWriter{fn: appendLog})
	appendLog("старт службы " + tunnelName + " (конфиг " + confPath + ")")
	data, err := os.ReadFile(confPath)
	if err != nil {
		appendLog("не читается конфиг: " + err.Error())
		return 1
	}
	if err := awgtunnel.RunService(string(data), tunnelName, logPath); err != nil {
		appendLog("служба завершилась с ошибкой: " + err.Error())
		return 1
	}
	appendLog("служба " + tunnelName + " остановлена")
	return 0
}

type logWriter struct{ fn func(string) }

func (w logWriter) Write(p []byte) (int, error) {
	w.fn(string(p))
	return len(p), nil
}
