package rules

import (
	"sync"
	"time"

	"diskwise/internal/scan"
)

var (
	openMu   sync.Mutex
	openAt   time.Time
	openList map[string]string
)

// openFiles maps each file that a program has open to the program's name. The
// answer is kept for a short time, because asking the system takes a while.
func openFiles() map[string]string {
	openMu.Lock()
	defer openMu.Unlock()
	if openList == nil || time.Since(openAt) > 20*time.Second {
		openList, openAt = readOpenFiles(), time.Now()
	}
	return openList
}

// user returns a program that has files open inside the finding.
func (f *Finding) user(open map[string]string) string {
	if f.shared || f.Cmd != nil || f.Risk >= Manual {
		return ""
	}
	for _, n := range f.Nodes {
		dir := n.Path()
		for p, name := range open {
			if scan.Within(p, dir) {
				return name
			}
		}
	}
	return ""
}
