package scan

import (
	"os"
	"syscall"
)

const sfDataless = 0x40000000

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
	return stat{uint64(st.Dev), st.Ino, uint64(st.Nlink), st.Blocks * 512, st.Flags&sfDataless != 0}
}

// joined handles "/", where macOS joins a sealed system volume and a data
// volume: follow the joins, and skip the second view of the same data.
func joined(root string, devs map[uint64]bool, skip map[string]bool) {
	const data = "/System/Volumes/Data"
	if root != "/" {
		return
	}
	if fi, err := os.Lstat(data); err == nil {
		devs[statOf(data, fi).dev] = true
		skip[data] = true
	}
}
