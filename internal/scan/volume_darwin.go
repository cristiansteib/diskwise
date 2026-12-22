package scan

import (
	"os"
	"path/filepath"
)

// Volumes lists the system disk and other mounted disks.
func Volumes() []Volume {
	out := []Volume{VolumeOf("/")}
	seen := map[uint64]bool{}
	if fi, err := os.Stat("/"); err == nil {
		seen[statOf("/", fi).dev] = true
	}
	mounts, _ := filepath.Glob("/Volumes/*")
	for _, p := range mounts {
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() || filepath.Base(p) == "Recovery" || seen[statOf(p, fi).dev] {
			continue
		}
		seen[statOf(p, fi).dev] = true
		if v := VolumeOf(p); v.Total > 0 {
			out = append(out, v)
		}
	}
	return out
}
