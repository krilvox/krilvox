// Package applog — общий журнал приложения и перехват аварийного завершения.
//
// Пишет в основной журнал (ProgramData) и в пользовательскую копию, чтобы
// журнал можно было прочитать без прав администратора. Файлы ротируются по
// размеру. Необработанные паники и фатальные ошибки среды выполнения
// дополнительно пишутся в crash.log через debug.SetCrashOutput.
package applog

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

const (
	maxFileSize = 5 << 20 // 5 МиБ на файл
	rotateKeep  = 4       // храним krilvox.log и .1 … .4
)

type target struct {
	path string
	file *os.File
	size int64
}

var (
	mu      sync.Mutex
	targets []*target
)

// Init открывает журнальные файлы (основной и дополнительные копии).
// Повторный вызов добавляет новые пути, уже открытые пропускает.
func Init(paths ...string) error {
	mu.Lock()
	defer mu.Unlock()
	opened := map[string]bool{}
	for _, t := range targets {
		opened[filepath.Clean(t.path)] = true
	}
	var firstErr error
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if opened[p] {
			continue
		}
		opened[p] = true
		t, err := openTarget(p)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		targets = append(targets, t)
	}
	return firstErr
}

func openTarget(path string) (*target, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	return &target{path: path, file: f, size: size}, nil
}

func rotateLocked(t *target) {
	_ = t.file.Close()
	for i := rotateKeep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", t.path, i), fmt.Sprintf("%s.%d", t.path, i+1))
	}
	_ = os.Rename(t.path, t.path+".1")
	if f, err := os.OpenFile(t.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		t.file = f
		t.size = 0
	} else {
		// Если открыть заново не удалось, пишем по возможности в старый дескриптор
		// не получится — помечаем размером, чтобы не пытаться ротировать снова.
		t.file = nil
		t.size = 0
	}
}

// Write пишет одну строку уровня level (INFO/WARN/ERROR/DEBUG) во все журналы.
func Write(level, msg string) {
	line := time.Now().Format("2006-01-02 15:04:05.000") + " " + strings.ToUpper(level) + " " + msg + "\n"
	mu.Lock()
	defer mu.Unlock()
	for _, t := range targets {
		if t.file == nil {
			continue
		}
		if t.size+int64(len(line)) > maxFileSize {
			rotateLocked(t)
			if t.file == nil {
				continue
			}
		}
		n, err := t.file.WriteString(line)
		if err == nil {
			t.size += int64(n)
		}
	}
}

func Info(format string, args ...any)  { Write("INFO", fmt.Sprintf(format, args...)) }
func Warn(format string, args ...any)  { Write("WARN", fmt.Sprintf(format, args...)) }
func Error(format string, args ...any) { Write("ERROR", fmt.Sprintf(format, args...)) }

// Writer возвращает io.Writer для стандартного log: каждая запись уходит
// в общий журнал как строка INFO. Используется для вывода сторонних пакетов.
func Writer(prefix string) writer { return writer{prefix: prefix} }

type writer struct{ prefix string }

func (w writer) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\r\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if w.prefix != "" {
			Write("INFO", w.prefix+": "+line)
		} else {
			Write("INFO", line)
		}
	}
	return len(p), nil
}

// Slog возвращает журнал для системных сообщений библиотеки интерфейса.
func Slog() *slog.Logger {
	return slog.New(slog.NewTextHandler(Writer("wails"), &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// RecoverPanic перехватывает панику в текущей горутине и пишет стек в журнал.
// Используется как `defer RecoverPanic("имя")`.
func RecoverPanic(component string) {
	if r := recover(); r != nil {
		Error("ПАНИКА в %s: %v\n%s", component, r, debug.Stack())
	}
}

// Go запускает функцию в отдельной горутине с перехватом паники: сбой
// фоновой задачи пишется в журнал и не завершает всё приложение.
func Go(component string, fn func()) {
	go func() {
		defer RecoverPanic(component)
		fn()
	}()
}

// Run выполняет fn с перехватом паники и возвращает её как ошибку, записав
// стек в журнал. Нужен для фоновых задач, результат которых передаётся
// обратно в цикл супервизора: паника не должна оставлять задачу без ответа.
func Run(component string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("внутренняя ошибка (%s): %v", component, r)
			Error("ПАНИКА в %s: %v\n%s", component, r, debug.Stack())
		}
	}()
	return fn()
}

// EnableCrashOutput направляет необработанные паники и фатальные ошибки
// (например, конкурентную запись в map) в файл: он остаётся на диске после
// аварийного завершения процесса.
func EnableCrashOutput(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "\n===== %s Krilvox crash capture (pid %d) =====\n",
		time.Now().Format("2006-01-02 15:04:05"), os.Getpid())
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// Close закрывает файлы журнала (для тестов и аккуратного завершения).
func Close() {
	mu.Lock()
	defer mu.Unlock()
	for _, t := range targets {
		if t.file != nil {
			_ = t.file.Sync()
			_ = t.file.Close()
			t.file = nil
		}
	}
	targets = nil
}
