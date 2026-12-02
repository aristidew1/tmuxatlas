package live

import (
	"context"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu    sync.Mutex
	calls []map[string]map[string]uint64
	ch    chan struct{}
}

func newRecorder() *recorder { return &recorder{ch: make(chan struct{}, 64)} }

func (r *recorder) publish(_ context.Context, key string, counters map[string]uint64) error {
	copied := map[string]uint64{}
	for topic, counter := range counters {
		copied[topic] = counter
	}
	r.mu.Lock()
	r.calls = append(r.calls, map[string]map[string]uint64{key: copied})
	r.mu.Unlock()
	r.ch <- struct{}{}
	return nil
}

func (r *recorder) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no announcement")
	}
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *recorder) last(key string) map[string]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.calls) - 1; i >= 0; i-- {
		if counters, ok := r.calls[i][key]; ok {
			return counters
		}
	}
	return nil
}

func TestABurstIsOneAnnouncement(t *testing.T) {
	rec := newRecorder()
	a := New(rec.publish, Options{MinInterval: time.Hour, Batch: 10 * time.Millisecond})
	defer a.Close()
	for i := 0; i < 500; i++ {
		a.Changed(TopicAutoloop)
	}
	rec.wait(t)
	time.Sleep(60 * time.Millisecond)
	if got := rec.count(); got != 1 {
		t.Fatalf("announcements = %d, want 1", got)
	}
	if got := rec.last(MetadataKey)[TopicAutoloop]; got != 1 {
		t.Fatalf("counter = %d, want 1", got)
	}
}

func TestAChangeDuringTheQuietTimeIsAnnouncedLater(t *testing.T) {
	rec := newRecorder()
	a := New(rec.publish, Options{MinInterval: 120 * time.Millisecond, Batch: 5 * time.Millisecond})
	defer a.Close()
	a.Changed(TopicLoops)
	rec.wait(t)
	first := time.Now()
	a.Changed(TopicLoops)
	rec.wait(t)
	if waited := time.Since(first); waited < 80*time.Millisecond {
		t.Fatalf("second announcement after %s, want the quiet time respected", waited)
	}
	if got := rec.last(MetadataKey)[TopicLoops]; got != 2 {
		t.Fatalf("counter = %d, want 2", got)
	}
}

func TestAdminTopicsStayOutOfTheKeyOfEveryAccount(t *testing.T) {
	rec := newRecorder()
	a := New(rec.publish, Options{MinInterval: time.Hour, Batch: 5 * time.Millisecond})
	defer a.Close()
	a.Changed(TopicDeploy)
	rec.wait(t)
	if rec.last(MetadataKey) != nil {
		t.Fatalf("an admin topic was published to every account: %v", rec.last(MetadataKey))
	}
	if got := rec.last(AdminMetadataKey)[TopicDeploy]; got != 1 {
		t.Fatalf("admin counter = %d, want 1", got)
	}
	a.Changed(TopicAutoloop)
	rec.wait(t)
	if _, leaked := rec.last(MetadataKey)[TopicDeploy]; leaked {
		t.Fatal("the key of every account carries an admin topic")
	}
	if ForEveryAccount(TopicDeploy) || !ForEveryAccount(TopicAutoloop) {
		t.Fatal("wrong audience for a topic")
	}
}

func TestARegisteredTopicIsListedBeforeItChanges(t *testing.T) {
	rec := newRecorder()
	a := New(rec.publish, Options{MinInterval: time.Hour, Batch: 5 * time.Millisecond})
	defer a.Close()
	hook := a.Hook(TopicAutoloop)
	a.Register(TopicSudo)
	rec.wait(t)
	rec.wait(t)
	if counter, listed := rec.last(MetadataKey)[TopicAutoloop]; !listed || counter != 0 {
		t.Fatalf("autoloop listed=%v counter=%d, want listed at 0", listed, counter)
	}
	if counter, listed := rec.last(AdminMetadataKey)[TopicSudo]; !listed || counter != 0 {
		t.Fatalf("sudo listed=%v counter=%d, want listed at 0", listed, counter)
	}
	hook()
	rec.wait(t)
	if got := rec.last(MetadataKey)[TopicAutoloop]; got != 1 {
		t.Fatalf("counter = %d, want 1", got)
	}
}

func TestANilAnnouncerAndAClosedOneDoNothing(t *testing.T) {
	var none *Announcer
	none.Changed(TopicLoops)
	none.Close()
	rec := newRecorder()
	a := New(rec.publish, Options{Batch: 5 * time.Millisecond})
	a.Close()
	a.Changed(TopicLoops)
	a.Close()
	time.Sleep(30 * time.Millisecond)
	if rec.count() != 0 {
		t.Fatal("a closed announcer published")
	}
}
