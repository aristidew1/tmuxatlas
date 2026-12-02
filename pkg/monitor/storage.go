package monitor

import (
	"context"
	"sync"
	"time"
)

type StorageEntry struct {
	Name      string         `json:"name"`
	Bytes     uint64         `json:"bytes"`
	Directory bool           `json:"directory,omitempty"`
	Entries   []StorageEntry `json:"entries,omitempty"`
	Other     uint64         `json:"other,omitempty"`
}

type StorageScan struct {
	Root        StorageEntry `json:"root"`
	CollectedAt time.Time    `json:"collected_at"`
	Skipped     int          `json:"skipped,omitempty"`
}

type StorageStatus struct {
	Scan     *StorageScan `json:"scan,omitempty"`
	Scanning bool         `json:"scanning"`
	Error    string       `json:"error,omitempty"`
}

// StorageInventory shares one on-demand scan between clients and keeps the
// previous result available while a new scan runs.
type StorageInventory struct {
	mu      sync.Mutex
	status  StorageStatus
	lastRun time.Time
}

func (i *StorageInventory) Snapshot(ctx context.Context, refresh bool) StorageStatus {
	i.mu.Lock()
	defer i.mu.Unlock()

	stale := i.status.Scan == nil || time.Since(i.status.Scan.CollectedAt) >= 10*time.Minute
	if !i.status.Scanning && time.Since(i.lastRun) >= 30*time.Second && (refresh || stale) {
		// Failed scans are retried on an explicit refresh, not by the polling
		// request that collects their result.
		if i.status.Error != "" && !refresh {
			return i.status
		}
		i.lastRun = time.Now()
		i.status.Scanning = true
		i.status.Error = ""
		go i.collect(ctx)
	}
	return i.status
}

func (i *StorageInventory) collect(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	scan, err := scanStorage(ctx, "/")

	i.mu.Lock()
	defer i.mu.Unlock()
	i.status.Scanning = false
	if err != nil {
		i.status.Error = "L’analyse du disque n’a pas abouti. Réessayez dans un instant."
		if ctx.Err() == context.DeadlineExceeded {
			i.status.Error = "L’analyse du disque a dépassé 90 secondes."
		}
		return
	}
	i.status.Scan = scan
}
