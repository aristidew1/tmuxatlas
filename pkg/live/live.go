// Package live announces that a part of the server's data changed, so that open
// browser tabs read it again at once instead of polling.
//
// A manager calls Changed(topic) after a write. The announcer keeps one counter
// per topic and publishes them through the state WebSocket: the browser compares
// the counters with the ones it knows and refetches what moved.
//
// Changed never blocks and never calls back into the caller: it only marks the
// topic and wakes a goroutine. It is safe to call while holding a manager lock.
package live

import (
	"context"
	"sync"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/state"
)

// Topics announced by the server. A topic is also the first element of the
// query keys of the web app (web/src/lib/live.ts).
const (
	TopicAutoloop  = "autoloop"
	TopicLoops     = "loops"
	TopicSudo      = "sudo"
	TopicDBBackups = "db-backups"
	TopicDeploy    = "deploy"
	TopicTUIWatch  = "tui-watch"
)

// userTopics are announced to every account. The others only reach accounts
// that can open the admin pages they belong to.
var userTopics = map[string]bool{
	TopicAutoloop: true,
	TopicLoops:    true,
}

// MetadataKey and AdminMetadataKey are the state metadata entries that carry the
// counters: topics every account may hear about, and the others.
const (
	MetadataKey      = state.MetadataLive
	AdminMetadataKey = state.MetadataLiveAdmin
)

// ForEveryAccount reports whether a topic is announced to accounts with the
// "user" role.
func ForEveryAccount(topic string) bool { return userTopics[topic] }

// Publish receives the counters of one metadata key each time one of them moved.
type Publish func(ctx context.Context, key string, counters map[string]uint64) error

// Options configure an Announcer.
type Options struct {
	// MinInterval is the shortest time between two announcements of one topic
	// (default 2 s, the fastest poll the announcements replace). The first change
	// after a quiet period goes out at once.
	MinInterval time.Duration
	// Batch groups changes that arrive together (default 40 ms).
	Batch time.Duration
	Now   func() time.Time
}

// Announcer coalesces change notices and publishes per-topic counters.
type Announcer struct {
	publish Publish
	min     time.Duration
	batch   time.Duration
	now     func() time.Time

	mu       sync.Mutex
	counters map[string]uint64
	dirty    map[string]bool
	// listed holds the metadata keys whose list of topics grew since the last flush.
	listed   map[string]bool
	last     map[string]time.Time
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// New starts an announcer. Close stops it.
func New(publish Publish, opts Options) *Announcer {
	if opts.MinInterval <= 0 {
		opts.MinInterval = 2 * time.Second
	}
	if opts.Batch <= 0 {
		opts.Batch = 40 * time.Millisecond
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	a := &Announcer{
		publish: publish, min: opts.MinInterval, batch: opts.Batch, now: opts.Now,
		counters: map[string]uint64{}, dirty: map[string]bool{}, last: map[string]time.Time{},
		listed: map[string]bool{},
		wake:   make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	go a.run()
	return a
}

// Changed marks a topic as changed. A nil announcer does nothing.
func (a *Announcer) Changed(topic string) {
	if a == nil || topic == "" {
		return
	}
	a.mu.Lock()
	a.dirty[topic] = true
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Register lists a topic as announced by this server. The browser stops polling a
// topic only once it is listed: register a topic when, and only when, every change
// of its data calls Changed.
func (a *Announcer) Register(topic string) {
	if a == nil || topic == "" {
		return
	}
	a.mu.Lock()
	if _, known := a.counters[topic]; !known {
		a.counters[topic] = 0
		a.listed[keyOf(topic)] = true
	}
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Hook registers a topic and returns the function that announces it, for the
// options of a manager.
func (a *Announcer) Hook(topic string) func() {
	if a == nil {
		return nil
	}
	a.Register(topic)
	return func() { a.Changed(topic) }
}

func keyOf(topic string) string {
	if userTopics[topic] {
		return MetadataKey
	}
	return AdminMetadataKey
}

// Close stops the announcer; pending notices are dropped.
func (a *Announcer) Close() {
	if a == nil {
		return
	}
	a.stopOnce.Do(func() { close(a.stop) })
	<-a.done
}

func (a *Announcer) run() {
	defer close(a.done)
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	armed := false
	arm := func(d time.Duration) {
		if armed && !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
		armed = true
	}
	for {
		select {
		case <-a.stop:
			timer.Stop()
			return
		case <-a.wake:
			if !armed {
				arm(a.batch)
			}
		case <-timer.C:
			armed = false
			if next := a.flush(); next > 0 {
				arm(next)
			}
		}
	}
}

// flush publishes the topics that are due and returns the delay before the next
// one, or zero when nothing waits.
func (a *Announcer) flush() time.Duration {
	now := a.now()
	a.mu.Lock()
	var next time.Duration
	moved := a.listed
	a.listed = map[string]bool{}
	for topic := range a.dirty {
		if wait := a.min - now.Sub(a.last[topic]); wait > 0 && !a.last[topic].IsZero() {
			if next == 0 || wait < next {
				next = wait
			}
			continue
		}
		delete(a.dirty, topic)
		a.counters[topic]++
		a.last[topic] = now
		moved[keyOf(topic)] = true
	}
	payloads := map[string]map[string]uint64{}
	for key, changed := range moved {
		if !changed {
			continue
		}
		payload := map[string]uint64{}
		for topic, counter := range a.counters {
			if keyOf(topic) == key {
				payload[topic] = counter
			}
		}
		payloads[key] = payload
	}
	a.mu.Unlock()

	for key, payload := range payloads {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = a.publish(ctx, key, payload)
		cancel()
	}
	return next
}
