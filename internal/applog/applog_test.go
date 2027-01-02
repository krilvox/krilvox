package applog

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitWritesToAllTargetsAndRotates(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "main", "krilvox.log")
	b := filepath.Join(dir, "copy", "krilvox.log")
	Close()
	if err := Init(a, b); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer Close()

	Info("привет %d", 42)
	for _, p := range []string{a, b} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if !strings.Contains(string(data), "INFO привет 42") {
			t.Fatalf("в %s нет записи: %q", p, data)
		}
	}

	// Файл больше предела должен ротироваться, старый уходит в .1.
	if err := os.WriteFile(a, make([]byte, maxFileSize+10), 0o644); err != nil {
		t.Fatal(err)
	}
	Close()
	if err := Init(a); err != nil {
		t.Fatalf("Init после ротации: %v", err)
	}
	Info("после ротации")
	if _, err := os.Stat(a + ".1"); err != nil {
		t.Fatalf("нет ротированного файла %s.1: %v", a, err)
	}
	data, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "после ротации") {
		t.Fatalf("новая запись не попала в журнал: %q", data)
	}
}

func TestRunRecoversPanicAsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "krilvox.log")
	Close()
	if err := Init(path); err != nil {
		t.Fatal(err)
	}
	defer Close()

	err := Run("тест", func() error {
		panic("бум")
	})
	if err == nil || !strings.Contains(err.Error(), "бум") {
		t.Fatalf("ожидалась ошибка паники, получено: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "ПАНИКА в тест: бум") {
		t.Fatalf("паника не записана в журнал: %q", data)
	}

	// Обычная ошибка возвращается как есть, паники нет.
	want := errors.New("обычная")
	if got := Run("тест", func() error { return want }); !errors.Is(got, want) {
		t.Fatalf("Run вернул %v, ожидалось %v", got, want)
	}
}
