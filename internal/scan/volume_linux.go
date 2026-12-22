package scan

import (
	"bufio"
	"os"
	"strings"
)

type mount struct{ source, path string }

// mounts lists what is mounted from a real disk.
func mounts() (out []mount) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`)
	for sc := bufio.NewScanner(f); sc.Scan(); {
		p := strings.Fields(sc.Text())
		if len(p) < 3 || p[2] == "squashfs" || p[2] == "iso9660" {
			continue
		}
		if strings.HasPrefix(p[0], "/dev/") || p[2] == "zfs" || p[1] == "/" {
			out = append(out, mount{p[0], unescape.Replace(p[1])})
		}
	}
	return out
}

// Volumes lists the system disk and other mounted disks.
func Volumes() []Volume {
	out := []Volume{VolumeOf("/")}
	ms := mounts()
	seen := map[string]bool{}
	for _, m := range ms {
		if m.path == "/" {
			seen[m.source] = true
		}
	}
	for _, m := range ms {
		if fi, err := os.Stat(m.path); seen[m.source] || err != nil || !fi.IsDir() {
			continue
		}
		seen[m.source] = true
		if v := VolumeOf(m.path); v.Total > 0 {
			out = append(out, v)
		}
	}
	return out
}
