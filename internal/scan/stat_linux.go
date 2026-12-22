package scan

import (
	"os"
	"syscall"
)

type stat struct {
	dev, ino, links uint64
	size            int64
	dataless        bool
}

func statOf(_ string, fi os.FileInfo) stat {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return stat{size: fi.Size()}
	}
	return stat{uint64(st.Dev), st.Ino, uint64(st.Nlink), st.Blocks * 512, false}
}

// joined handles file systems such as btrfs, which mount several parts of
// one disk at different places, each with a device number of its own.
func joined(root string, devs map[uint64]bool, _ map[string]bool) {
	ms := mounts()
	for _, m := range ms {
		if m.path != root {
			continue
		}
		for _, o := range ms {
			if fi, err := os.Lstat(o.path); o.source == m.source && Within(o.path, root) && err == nil {
				devs[statOf(o.path, fi).dev] = true
			}
		}
	}
}
