package loops

import (
	"bytes"
	"strings"
	"sync"
	"time"
)

// liveRateLimitGrace waits briefly after a limit banner appears on stdout so
// any following reset-time line can be captured and normal output can disarm
// a false positive before killing the agent process group.
var liveRateLimitGrace = 2 * time.Second

const (
	liveDisarmNormalLines = 4
	liveDisarmNormalBytes = 300
)

type rateLimitWatcher struct {
	mu          sync.Mutex
	cancel      func()
	partial     []byte
	armed       bool
	timer       *time.Timer
	triggered   bool
	stopped     bool
	triggerLine string
	normalLines int
	normalBytes int
}

func newRateLimitWatcher(cancel func()) *rateLimitWatcher {
	return &rateLimitWatcher{cancel: cancel}
}

func (w *rateLimitWatcher) Feed(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped || w.triggered {
		return
	}
	w.partial = append(w.partial, chunk...)
	for {
		idx := bytes.IndexByte(w.partial, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(w.partial[:idx]), "\r")
		w.partial = append([]byte(nil), w.partial[idx+1:]...)
		w.processLineLocked(line)
		if w.triggered || w.stopped {
			return
		}
	}
	if !w.armed && len(w.partial) > 0 {
		tailLine := strings.TrimRight(string(w.partial), "\r")
		if isLiveRateLimitLine(tailLine) {
			w.armLocked(tailLine)
		}
	}
}

func (w *rateLimitWatcher) processLineLocked(line string) {
	trimmed := strings.TrimSpace(stripANSI(line))
	if trimmed == "" {
		return
	}
	if isLiveRateLimitLine(trimmed) {
		if !w.armed {
			w.armLocked(trimmed)
			return
		}
		w.normalLines = 0
		w.normalBytes = 0
		if len(w.triggerLine) < 400 && !strings.Contains(w.triggerLine, trimmed) {
			w.triggerLine += "\n" + trimmed
		}
		return
	}
	if !w.armed {
		return
	}
	if isRetryOrWaitLine(trimmed) {
		w.normalLines = 0
		w.normalBytes = 0
		if len(w.triggerLine) < 400 && !strings.Contains(w.triggerLine, trimmed) {
			w.triggerLine += "\n" + trimmed
		}
		return
	}
	w.normalLines++
	w.normalBytes += len(trimmed)
	if w.normalLines >= liveDisarmNormalLines || w.normalBytes >= liveDisarmNormalBytes {
		w.disarmLocked()
	}
}

func (w *rateLimitWatcher) armLocked(line string) {
	w.armed = true
	w.triggerLine = strings.TrimSpace(stripANSI(line))
	w.normalLines = 0
	w.normalBytes = 0
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timer = time.AfterFunc(liveRateLimitGrace, w.fire)
}

func (w *rateLimitWatcher) disarmLocked() {
	w.armed = false
	w.triggerLine = ""
	w.normalLines = 0
	w.normalBytes = 0
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

func (w *rateLimitWatcher) fire() {
	w.mu.Lock()
	if w.stopped || !w.armed || w.triggered {
		w.mu.Unlock()
		return
	}
	w.triggered = true
	w.armed = false
	cancel := w.cancel
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *rateLimitWatcher) Stop() {
	w.mu.Lock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
}

func (w *rateLimitWatcher) Triggered() (bool, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.triggered, w.triggerLine
}

func rateLimitOutcomeFromWatcher(w *rateLimitWatcher, tail string, now time.Time) (bool, time.Time, string) {
	triggered, triggerLine := w.Triggered()
	if !triggered {
		return false, time.Time{}, ""
	}
	source := tail
	if strings.TrimSpace(source) == "" {
		source = triggerLine
	}
	resetAt := parseResetTime(source, now)
	reason := extractRateLimitLine(source)
	if reason == "Limite d'utilisation / tokens atteinte" && triggerLine != "" {
		reason = extractRateLimitLine(triggerLine)
	}
	return true, resetAt, reason
}
