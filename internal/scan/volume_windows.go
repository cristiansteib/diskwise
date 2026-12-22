package scan

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// SystemRoot is the place that holds the operating system.
func SystemRoot() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return strings.ToUpper(d) + `\`
	}
	return `C:\`
}

// VolumeOf reports the capacity of the disk that holds path.
func VolumeOf(path string) Volume {
	root := filepath.VolumeName(path) + `\`
	v := Volume{Name: path, Path: path}
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return v
	}
	var free, total, all uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, &all) == nil {
		v.Total, v.Free = int64(total), int64(free)
	}
	if path == root {
		label := make([]uint16, windows.MAX_PATH+1)
		if windows.GetVolumeInformation(p, &label[0], uint32(len(label)), nil, nil, nil, nil, 0) == nil {
			if s := windows.UTF16ToString(label); s != "" {
				v.Name = s + " (" + strings.TrimSuffix(root, `\`) + ")"
			}
		}
	}
	return v
}

// Volumes lists the system disk and other fixed or removable disks.
func Volumes() []Volume {
	sys := SystemRoot()
	out := []Volume{VolumeOf(sys)}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return out
	}
	for i := range 26 {
		root := string(rune('A'+i)) + `:\`
		if mask&(1<<i) == 0 || root == sys {
			continue
		}
		p, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		if t := windows.GetDriveType(p); t != windows.DRIVE_FIXED && t != windows.DRIVE_REMOVABLE {
			continue
		}
		if v := VolumeOf(root); v.Total > 0 {
			out = append(out, v)
		}
	}
	return out
}
