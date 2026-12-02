package monitor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestScanStorageUsesAllocatedBlocksAndCountsHardLinksOnce(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "data")
	if err := os.WriteFile(file, make([]byte, 32<<10), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(project, "copy")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(project, filepath.Join(root, "shortcut")); err != nil {
		t.Fatal(err)
	}
	sparse, err := os.Create(filepath.Join(project, "sparse"))
	if err != nil {
		t.Fatal(err)
	}
	err = sparse.Truncate(1 << 30)
	sparse.Close()
	if err != nil {
		t.Fatal(err)
	}

	scan, err := scanStorage(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Root.Entries) == 0 {
		t.Fatal("expected ranked entries")
	}
	largest := scan.Root.Entries[0]
	if largest.Name != "project" || !largest.Directory || len(largest.Entries) != 1 {
		t.Fatalf("unexpected project inventory: %+v", largest)
	}
	var stat unix.Stat_t
	if err := unix.Stat(file, &stat); err != nil {
		t.Fatal(err)
	}
	if want := uint64(stat.Blocks) * 512; largest.Entries[0].Bytes != want {
		t.Fatalf("allocated bytes = %d, want %d", largest.Entries[0].Bytes, want)
	}
	if largest.Bytes != largest.Other+largest.Entries[0].Bytes {
		t.Fatal("project bytes do not reconcile with the visible entries")
	}
}

func TestScanStorageStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := scanStorage(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatalf("scan error = %v, want context.Canceled", err)
	}
}
