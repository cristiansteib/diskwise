package clean

import (
	"os"
	"strings"
)

// mountPoints lists every mount, bind mounts included.
func mountPoints() (out []string) {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 4 {
			out = append(out, unescape.Replace(f[4]))
		}
	}
	return out
}
