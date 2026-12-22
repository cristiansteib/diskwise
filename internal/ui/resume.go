package ui

import (
	"encoding/json"
	"os"

	"diskwise/internal/scan"
)

// resumeEnv tells the app that an update starts where the user was.
const resumeEnv = "DISKWISE_RESUME"

type resume struct {
	Roots []string
	Tab   int
	Kind  int // the open category, or -1
}

// saveScreen keeps the screen for the start after an update.
func (m *model) saveScreen() error {
	if m.progs == nil {
		return nil // still choosing disks
	}
	r := resume{Roots: m.roots, Tab: m.tab, Kind: -1}
	if m.inKind {
		r.Kind = int(m.kind)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.Setenv(resumeEnv, string(b))
}

// loadScreen goes back to the saved screen. It reports whether there is one.
func (m *model) loadScreen() bool {
	s := os.Getenv(resumeEnv)
	_ = os.Unsetenv(resumeEnv)
	r := resume{Kind: -1}
	if json.Unmarshal([]byte(s), &r) != nil || len(r.Roots) == 0 || r.Tab < 0 || r.Tab >= numTabs {
		return false
	}
	m.roots, m.tab = r.Roots, r.Tab
	if r.Kind >= 0 && r.Kind < int(scan.NumCats) {
		m.reopen = func() { m.openKind(scan.Category(r.Kind)) }
	}
	return true
}
