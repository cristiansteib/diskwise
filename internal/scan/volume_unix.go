//go:build unix

package scan

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// SystemRoot is the place that holds the operating system.
func SystemRoot() string { return "/" }

// VolumeOf reports the capacity of the disk that holds path.
func VolumeOf(path string) Volume {
	v := Volume{Name: filepath.Base(path), Path: path}
	var st unix.Statfs_t
	if unix.Statfs(path, &st) == nil {
		v.Total = int64(st.Blocks) * int64(st.Bsize)
		v.Free = int64(st.Bavail) * int64(st.Bsize)
	}
	if path == "/" {
		v.Name = "System disk"
	}
	return v
}
