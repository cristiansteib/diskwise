//go:build unix

package rules

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// readOpenFiles asks /proc on Linux and lsof elsewhere.
func readOpenFiles() map[string]string {
	out := map[string]string{}
	self := os.Getpid()
	if procs, _ := filepath.Glob("/proc/[0-9]*/fd"); len(procs) > 0 {
		for _, dir := range procs {
			proc := filepath.Dir(dir)
			if proc == "/proc/"+strconv.Itoa(self) {
				continue
			}
			links := []string{proc + "/cwd", proc + "/exe"}
			for _, name := range list(dir) {
				links = append(links, filepath.Join(dir, name))
			}
			comm, _ := os.ReadFile(proc + "/comm")
			for _, l := range links {
				if p, err := os.Readlink(l); err == nil && strings.HasPrefix(p, "/") {
					out[p] = strings.TrimSpace(string(comm))
				}
			}
			// Loaded libraries are mapped, not open.
			maps, _ := os.ReadFile(proc + "/maps")
			for l := range strings.Lines(string(maps)) {
				if i := strings.IndexByte(l, '/'); i > 0 {
					out[strings.TrimSpace(l[i:])] = strings.TrimSpace(string(comm))
				}
			}
		}
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// lsof exits with 1 when it could not see everything; the rest is good.
	data, _ := exec.CommandContext(ctx, "lsof", "-nPwl", "-Fcn").Output()
	name, skip := "", false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "p"):
			skip = l == "p"+strconv.Itoa(self)
		case strings.HasPrefix(l, "c"):
			name = l[1:]
		case strings.HasPrefix(l, "n/") && !skip:
			out[l[1:]] = name
		}
	}
	return out
}
