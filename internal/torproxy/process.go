package torproxy

import (
	"os"
	"os/exec"
	"sync"
	"time"
)

type process struct {
	cmd     *exec.Cmd
	job     any
	logFile *os.File
	done    chan struct{}
	once    sync.Once
	exitErr error
}

func newProcess(cmd *exec.Cmd, logFile *os.File) *process {
	p := &process{cmd: cmd, logFile: logFile, done: make(chan struct{})}
	p.job = attachJob(cmd)
	return p
}

func (p *process) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *process) markDone(err error) {
	p.once.Do(func() {
		p.exitErr = err
		close(p.done)
	})
}

func (p *process) terminate() {
	killProcess(p.cmd, p.job)
	p.job = nil
}

func (p *process) wait(timeout time.Duration) {
	select {
	case <-p.done:
	case <-time.After(timeout):
	}
}
