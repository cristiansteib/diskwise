package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"diskwise/internal/rules"
	"diskwise/internal/scan"
)

const headerHeight = 2

// live is what the charts of the clean-up list show. It glides to the real
// values, and follows the disk while a cleanup runs.
type live struct {
	marked  [scan.NumCats]float64
	free    float64
	scale   int64 // all that can be cleaned
	kinds   map[*rules.Finding][scan.NumCats]int64
	running bool // a frame is on its way
	asking  bool // a measurement of the disk is on its way
	asked   time.Time
}

type (
	liveMsg   struct{}
	volumeMsg scan.Volume
)

func (m *model) kindsOf(f *rules.Finding) [scan.NumCats]int64 {
	k, ok := m.live.kinds[f]
	if !ok {
		for _, n := range f.Nodes {
			for i, s := range scan.KindsOf(n) {
				k[i] += s
			}
		}
		if m.live.kinds == nil {
			m.live.kinds = map[*rules.Finding][scan.NumCats]int64{}
		}
		m.live.kinds[f] = k
	}
	return k
}

// jobShare estimates how much of the running job is done, from the free space.
func (m *model) jobShare() float64 {
	if j := m.jobs[m.at]; !j.trash && j.size > 0 {
		return max(0, min(0.98, float64(m.volume.Free-m.free)/float64(j.size)))
	}
	return 0
}

// target is what the chart should show: what is marked, or what a running
// cleanup still has to do.
func (m *model) target() (t [scan.NumCats]float64) {
	add := func(kinds [scan.NumCats]int64, share float64) {
		for i, s := range kinds {
			t[i] += float64(s) * share
		}
	}
	switch {
	case m.working && m.at < len(m.jobs):
		add(m.jobs[m.at].kinds, 1-m.jobShare())
		for _, j := range m.jobs[m.at+1:] {
			add(j.kinds, 1)
		}
	case m.overlay == overlayConfirm:
		for _, j := range m.pending {
			add(j.kinds, 1)
		}
	default:
		for f := range m.marked {
			add(m.kindsOf(f), 1)
		}
	}
	return t
}

// animate asks for the next frame while something moves.
func (m *model) animate() tea.Cmd {
	if m.res == nil || m.live.running {
		return nil
	}
	if m.jobs == nil { // a cleanup and its result keep the scale
		m.live.scale = 0
		for _, f := range m.finds {
			if f.Selectable() {
				m.live.scale += f.Size()
			}
		}
	}
	if !m.working {
		if m.live.marked == m.target() && m.live.free == float64(m.volume.Free) {
			return nil
		}
	}
	m.live.running = true
	return tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return liveMsg{} })
}

// step draws one frame closer to the target.
func (m *model) step() tea.Cmd {
	if m.res == nil {
		return nil
	}
	near := func(v *float64, to float64) {
		if d := to - *v; math.Abs(d) < 1e6 {
			*v = to
		} else {
			*v += d * 0.25
		}
	}
	for i, to := range m.target() {
		near(&m.live.marked[i], to)
	}
	near(&m.live.free, float64(m.volume.Free))
	if !m.working || m.live.asking || time.Since(m.live.asked) < 200*time.Millisecond {
		return nil
	}
	m.live.asking, m.live.asked = true, time.Now()
	roots := m.roots
	return func() tea.Msg { return volumeMsg(scan.Capacity(roots)) }
}

// stripHeight is the space for the charts above the clean-up list.
func (m *model) stripHeight() int {
	if m.tab != tabClean && (m.tab != tabOverview || !m.inKind) || m.bodyHeight() < 20 || !m.wide() && m.bodyHeight() < 28 {
		return 0
	}
	return 4
}

// viewStrip shows what cleaning does to the disk, and what is marked by kind.
func (m *model) viewStrip() []string {
	t := m.theme
	var marked int64
	var segs []segment
	legend := ""
	for i, v := range m.live.marked {
		s := int64(v)
		marked += s
		segs = append(segs, segment{s, t.cats[i], "█"})
		if s > 0 {
			legend += fg(t.cats[i], "██") + " " + scan.Category(i).String() + " " + fg(t.dim, human(s)) + "   "
		}
	}
	if legend == "" {
		legend = fg(t.dim, "Mark something to see here what kind of files it is.")
		if m.jobs != nil {
			legend = fg(t.dim, "Nothing left to do.")
		}
	}
	free := int64(m.live.free)
	after := human(free) + " free"
	if !m.working {
		more := int64(0)
		if m.overlay == overlayConfirm {
			for _, j := range m.pending {
				if !j.trash {
					more += j.size
				}
			}
		} else {
			for f := range m.marked {
				if !f.Trashes() {
					more += f.Size()
				}
			}
		}
		if more > 0 {
			after += " → " + human(free+more)
		}
	}
	const label, right = 9, 28
	w := m.w - label - right - 1
	used := max(0, m.volume.Total-free-marked)
	disk := append([]segment{{used, t.dim, "░"}}, segs...)
	disk = append(disk, segment{free, t.track, "·"})
	name, scale := "Marked", max(m.live.scale, marked)
	if m.jobs != nil {
		name = "To do"
	}
	pick := append(segs, segment{scale - marked, t.track, "·"})
	return []string{
		pad(" Disk", label) + stacked(disk, w) + "  " + after,
		pad(" "+name, label) + stacked(pick, w) + "  " + bold(t.text, human(marked)) + fg(t.dim, " of "+human(scale)),
		pad("", label) + legend,
		fg(t.track, strings.Repeat("─", m.w)),
	}
}

// viewJobs shows a cleanup while it runs, and its result.
func (m *model) viewJobs() []string {
	t, w := m.theme, m.hintWidth()
	var gone, trashed, all int64
	failed := 0
	for _, j := range m.jobs {
		all += j.size
		if j.trash {
			trashed += j.gone
		} else {
			gone += j.gone
		}
		if j.err != nil {
			failed++
		}
	}
	var out []string
	done := gone + trashed
	if m.working {
		now := int64(m.jobShare() * float64(m.jobs[m.at].size))
		out = append(out, bold(t.text, fmt.Sprintf("Cleaning %d of %d", m.at+1, len(m.jobs))),
			bar(done+now, all, w-22, t.accent, t.track)+"  "+human(done+now)+" of "+human(all), "")
	} else {
		title := "✓ Freed " + human(gone)
		if gone == 0 && trashed > 0 {
			title = "✓ Done"
		}
		out = append(out, bold(t.level(rules.Leftovers), title))
		if trashed > 0 {
			out = append(out, fg(t.dim, human(trashed)+" is in the trash. Empty it to free the space."))
		}
		if failed > 0 {
			out = append(out, fg(t.critical, fmt.Sprintf("✕ %d did not work", failed)))
		}
		out = append(out, "")
	}
	room := max(1, m.paneHeight()-len(out)-1)
	if !m.wide() {
		room = max(1, m.hintHeight()-len(out))
	}
	from := max(0, min(m.at-room/2, len(m.jobs)-room))
	for i := from; i < min(len(m.jobs), from+room); i++ {
		j := m.jobs[i]
		size, name := j.size, printable(j.title)
		sign, c := "·", t.dim
		switch {
		case j.err != nil:
			sign, c, size = "✕", t.critical, j.gone
		case i < m.at:
			sign, c, size = "✓", t.level(rules.Leftovers), j.gone
		case m.working && i == m.at:
			sign, c = string([]rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[time.Now().UnixMilli()/90%10]), t.accent
			name = ansi.Truncate(name, w/2, "…") + " " + fg(t.dim, tail(printable(m.short(j.paths[0])), max(2, w/2-14)))
		}
		out = append(out, fg(c, sign)+" "+padLeft(human(size), 9)+"  "+name)
	}
	return out
}

// button draws a label that presses a key when it is clicked. x and y are its
// place on the screen.
func (m *model) button(label, key string, x, y int) string {
	s := " " + label + " "
	m.buttons = append(m.buttons, link{x: x, y: y, w: ansi.StringWidth(s), key: key})
	return m.solid(s)
}
