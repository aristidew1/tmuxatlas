package monitor

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	storageDepth = 5
	storageLimit = 8
)

type storageWalker struct {
	ctx     context.Context
	device  uint64
	mounts  map[string]bool
	links   map[uint64]bool
	skipped int
}

func scanStorage(ctx context.Context, path string) (*StorageScan, error) {
	mountInfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	mounts := make(map[string]bool)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(string(mountInfo), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 {
			mounts[unescape.Replace(fields[4])] = true
		}
	}

	root, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(root.Fd()), &stat); err != nil {
		return nil, err
	}
	walker := storageWalker{ctx: ctx, device: uint64(stat.Dev), mounts: mounts, links: make(map[uint64]bool)}
	entry := StorageEntry{Name: path, Bytes: uint64(stat.Blocks) * 512, Directory: true}
	walker.directory(root, path, &entry, 0)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &StorageScan{Root: entry, CollectedAt: time.Now(), Skipped: walker.skipped}, nil
}

func (w *storageWalker) directory(dir *os.File, path string, entry *StorageEntry, depth int) {
	fd := int(dir.Fd())
	for w.ctx.Err() == nil {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			if w.ctx.Err() != nil {
				return
			}
			childPath := filepath.Join(path, name)
			if w.mounts[childPath] {
				continue
			}
			var stat unix.Stat_t
			if err := unix.Fstatat(fd, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				w.skip(err)
				continue
			}
			if uint64(stat.Dev) != w.device {
				continue
			}
			isDir := stat.Mode&unix.S_IFMT == unix.S_IFDIR
			if !isDir && stat.Nlink > 1 {
				if w.links[stat.Ino] {
					continue
				}
				w.links[stat.Ino] = true
			}
			child := StorageEntry{Name: name, Bytes: uint64(stat.Blocks) * 512, Directory: isDir}
			if isDir {
				f, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
				if err == nil {
					subdir := os.NewFile(uintptr(f), childPath)
					w.directory(subdir, childPath, &child, depth+1)
					subdir.Close()
				} else {
					w.skip(err)
				}
			}
			entry.Bytes += child.Bytes
			if depth < storageDepth && child.Bytes > 0 {
				entry.add(child)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				w.skip(err)
			}
			break
		}
	}
	if depth < storageDepth {
		entry.Other = entry.Bytes
		for _, child := range entry.Entries {
			entry.Other -= child.Bytes
		}
	}
}

func (w *storageWalker) skip(err error) {
	if !errors.Is(err, os.ErrNotExist) {
		w.skipped++
	}
}

func (e *StorageEntry) add(child StorageEntry) {
	compare := func(a, b StorageEntry) int {
		if order := cmp.Compare(b.Bytes, a.Bytes); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	}
	index, _ := slices.BinarySearchFunc(e.Entries, child, compare)
	if index == storageLimit {
		return
	}
	if len(e.Entries) == storageLimit {
		e.Entries = e.Entries[:storageLimit-1]
	}
	e.Entries = slices.Insert(e.Entries, index, child)
}
