package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"diskwise/internal/rules"
	"diskwise/internal/scan"
)

const minW, minH = 60, 16

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "diskwise"
	return v
}

func (m *model) render() string {
	if m.w == 0 {
		return ""
	}
	if m.w < minW || m.h < minH {
		return fmt.Sprintf("Make the window at least %d×%d.", minW, minH)
	}
	m.buttons = nil
	var body []string
	h := m.bodyHeight()
	switch {
	case m.overlay == overlayHelp:
		body = m.viewHelp()
	case m.overlay == overlayConfirm:
		body = m.viewConfirm(h)
	case m.overlay == overlayVolumes:
		body = m.viewVolumes()
	case m.err != nil:
		body = []string{"", bold(m.theme.critical, "  The scan failed"), "  " + printable(m.err.Error()), "", "  Press r to try again or v to choose another disk."}
	case m.res == nil:
		body = m.viewScanning()
	case m.tab == tabOverview && m.inKind:
		body = m.withStrip(m.viewKind(m.listWidth()), m.viewKindHint())
	case m.tab == tabOverview:
		body = m.viewOverview(h)
	case m.tab == tabExplore:
		body = m.split(m.viewExplore(m.listWidth()), m.viewNodeHint(m.selected()))
	case m.tab == tabClean:
		body = m.withStrip(m.viewClean(m.listWidth()), m.viewFinding())
	case m.tab == tabBig:
		body = m.split(m.viewBig(m.listWidth()), m.viewNodeHint(m.selected()))
	default:
		body = m.viewCharts(h)
	}
	return m.header() + "\n" + block(body, m.w, h) + "\n" + m.footer()
}

// withStrip is a list of things to clean, with the charts above it. A
// cleanup takes the place of the hint.
func (m *model) withStrip(list, hint []string) []string {
	if m.jobs != nil {
		hint = m.viewJobs()
	}
	body := m.split(list, hint)
	if m.stripHeight() > 0 {
		body = append(m.viewStrip(), body...)
	}
	return body
}

func (m *model) bodyHeight() int { return m.h - 4 }

// paneHeight is what the list and its hint have.
func (m *model) paneHeight() int { return m.bodyHeight() - m.stripHeight() }

func (m *model) wide() bool { return m.w >= 100 }

func (m *model) listWidth() int {
	if m.wide() {
		return m.w * 6 / 10
	}
	return m.w
}

// listHeight is the number of rows below the two title lines of a list.
func (m *model) listHeight() int {
	h := m.paneHeight() - 2
	if !m.wide() {
		h -= m.hintHeight() + 1
	}
	return max(1, h)
}

func (m *model) hintHeight() int { return min(10, m.paneHeight()/2) }

// split puts the hint beside the list, or below it in a narrow window.
func (m *model) split(list, hint []string) []string {
	h, lw := m.paneHeight(), m.listWidth()
	if m.wide() {
		rule := strings.TrimSuffix(strings.Repeat(fg(m.theme.track, " │ ")+"\n", h), "\n")
		s := lipgloss.JoinHorizontal(lipgloss.Top, block(list, lw, h), rule, block(hint, m.w-lw-3, h))
		return strings.Split(s, "\n")
	}
	out := strings.Split(block(list, lw, m.listHeight()+2), "\n")
	out = append(out, fg(m.theme.track, strings.Repeat("─", m.w)))
	return append(out, hint...)
}

func (m *model) hintWidth() int {
	if m.wide() {
		return m.w - m.listWidth() - 4
	}
	return m.w - 1
}

func tabAt(x int) int {
	at := 1
	for i, n := range tabNames {
		w := len(n) + 4
		if x >= at && x < at+w {
			return i
		}
		at += w
	}
	return -1
}

func (m *model) header() string {
	t := m.theme
	s := " "
	for i, n := range tabNames {
		label := fmt.Sprintf(" %d %s ", i+1, n)
		if i == m.tab {
			s += lipgloss.NewStyle().Bold(true).Foreground(t.text).Background(t.selBG).Render(label)
		} else {
			s += fg(t.dim, label)
		}
	}
	right := ""
	if m.res != nil {
		right = fmt.Sprintf("%s free ", human(int64(m.live.free)))
		if m.freed > 0 {
			right = "freed " + human(m.freed) + " · " + right
		}
	}
	gap := m.w - ansi.StringWidth(s) - ansi.StringWidth(right)
	if gap > 0 {
		s += strings.Repeat(" ", gap) + fg(t.dim, right)
	}
	return pad(s, m.w) + "\n" + fg(t.track, strings.Repeat("─", m.w))
}

func (m *model) footer() string {
	t := m.theme
	status := ""
	switch {
	case m.status != "" && m.failed:
		status = fg(t.critical, "✕ "+printable(m.status))
	case m.status != "":
		status = fg(t.text, m.status)
	case m.freed+m.trashed > 0:
		status = fg(t.dim, "Freed "+human(m.freed)+", in the trash "+human(m.trashed))
	}
	keys := map[int]string{
		tabOverview: "↑ ↓ enter or click to open · tab next · v disks · r rescan · ? help · q quit",
		tabExplore:  "→ open · ← up · x to trash · o show in folder · ? help · q quit",
		tabClean:    "← → level · space mark · enter open · / filter · c clean · ? help · q quit",
		tabBig:      "enter explore · x to trash · o show in folder · ? help · q quit",
		tabCharts:   "tab next · v disks · r rescan · ? help · q quit",
	}[m.tab]
	if m.tab == tabOverview && m.inKind {
		keys = "space mark · c clean · x to trash · enter explore · ← back · ? help · q quit"
	}
	switch m.overlay {
	case overlayConfirm:
		keys = "y clean now · n cancel"
	case overlayHelp:
		keys = "any key closes this"
	case overlayVolumes:
		keys = "space mark · a all · enter scan · esc cancel"
	}
	version, w := m.viewVersion()
	return pad(" "+status, m.w-w) + version + "\n" + pad(" "+fg(t.dim, keys), m.w)
}

// viewVersion says which version runs and whether there is a newer one.
func (m *model) viewVersion() (string, int) {
	if m.up == nil {
		return "", 0
	}
	s := "diskwise " + m.up.Current
	switch {
	case !m.up.Released():
		s += " · local build"
	case m.latest != "":
		s = fg(m.theme.warning, s+" is outdated ")
		label := "u  Update to " + m.latest
		w := ansi.StringWidth(s) + len(label) + 3
		return s + m.button(label, updateKey, m.w-len(label)-3, m.h-2) + " ", w
	case m.checked:
		s += " · latest"
	}
	return fg(m.theme.dim, s) + " ", ansi.StringWidth(s) + 1
}

func (m *model) viewScanning() []string {
	t := m.theme
	if m.progs == nil {
		return nil
	}
	var files, bytes int64
	for _, p := range m.progs {
		files += p.Files.Load()
		bytes += p.Bytes.Load()
	}
	cur, _ := m.progs[0].Current.Load().(string)
	vol := scan.Capacity(m.roots)
	w := min(m.w-4, 80)
	return []string{
		"", "  " + bold(t.text, "Scanning "+printable(strings.Join(m.roots, " and "))), "",
		"  " + bar(bytes, vol.Used(), w, t.accent, t.track),
		"  " + fmt.Sprintf("%s in %s files · %.0fs", human(bytes), count(files), time.Since(m.started).Seconds()), "",
		"  " + fg(t.dim, tail(printable(cur), w)),
	}
}

func howAdmin() string {
	if runtime.GOOS == "windows" {
		return "Run diskwise in an administrator terminal to see them."
	}
	return "Install the admin scanner to see them: see README."
}

func (m *model) section(s string) string { return " " + bold(m.theme.text, s) }

// diskParts splits the disk into categories, what the scan cannot see, and free.
func (m *model) unseen() int64 { return max(0, m.volume.Used()-m.res.Root.Size) }

func (m *model) viewOverview(h int) []string {
	t, v := m.theme, m.volume
	w := m.w - 2
	out := []string{
		fmt.Sprintf(" %s  %s", bold(t.text, printable(v.Name)),
			fg(t.dim, fmt.Sprintf("%s used of %s (%s) · %s free", human(v.Used()), human(v.Total), pct(v.Used(), v.Total), human(v.Free)))),
	}
	line := " " + stacked(m.segments(), w)
	out = append(out, line, line, "")

	colW := w
	if m.wide() {
		colW = (w - 3) / 2
	}
	// Links hold the line in their column; the columns are placed at the end.
	var leftLinks, rightLinks []link
	selected := m.link
	mark := func(s string) string {
		if len(leftLinks)+len(rightLinks) == selected {
			return m.pick(s)
		}
		return s
	}
	left := []string{m.section("What uses the space")}
	can := m.kindSums()
	extra := 0 // a column for what can be cleaned
	if colW >= 60 {
		extra = 11
		left[0] = pad(left[0], colW-10) + fg(t.dim, "can clean")
	}
	canClean := func(k scan.Category) string {
		if extra == 0 || can[k] < rules.MinSize {
			return strings.Repeat(" ", extra)
		}
		return padLeft(human(can[k]), extra)
	}
	legend := func(c color.Color, char, name string, size int64) {
		left = append(left, " "+fg(c, char+char)+" "+pad(name, colW-22-extra)+padLeft(human(size), 9)+padLeft(pct(size, v.Total), 6))
	}
	for i, s := range m.res.Cats {
		if s > 0 {
			k := scan.Category(i)
			left = append(left, " "+fg(t.cats[i], "██")+mark(" "+pad(k.String(), colW-22-extra)+padLeft(human(s), 9)+padLeft(pct(s, v.Total), 6)+canClean(k)))
			leftLinks = append(leftLinks, link{y: len(left) - 1, open: func() { m.openKind(k) }})
		}
	}
	name := "Not visible to this scan"
	if !m.wholeDisks() {
		name = "Outside the scanned folder"
	}
	legend(t.dim, "░", name, m.unseen())
	legend(t.track, "·", "Free", v.Free)
	if m.res.Unreadable > 0 {
		left = append(left, "")
		msg := fmt.Sprintf("%s folders could not be read. %s", count(m.res.Unreadable), howAdmin())
		if m.res.Admin {
			msg = fmt.Sprintf("%s folders could not be read, even with admin rights. On macOS, give your terminal Full Disk Access.", count(m.res.Unreadable))
		}
		for _, l := range wrap(msg, colW-2) {
			left = append(left, " "+fg(t.dim, l))
		}
	}

	right := []string{m.section("What you can clean, by level")}
	sums := m.levelSums()
	for i, s := range m.levelBars(colW) {
		l := rules.Leftovers + rules.Level(i)
		if sums[l] == 0 {
			right = append(right, s)
			continue
		}
		right = append(right, mark(s))
		rightLinks = append(rightLinks, link{y: len(right) - 1, open: func() { m.openClean(l, "") }})
	}
	right = append(right, "", m.section("Biggest opportunities"))
	kinds := map[string]int64{}
	level := map[string]rules.Level{}
	for _, f := range m.finds {
		kinds[f.Title] += f.Size()
		level[f.Title] = max(level[f.Title], f.Level())
	}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if kinds[names[i]] != kinds[names[j]] {
			return kinds[names[i]] > kinds[names[j]]
		}
		return names[i] < names[j]
	})
	for _, k := range names[:min(8, len(names))] {
		right = append(right, mark(" "+m.badge(level[k])+" "+pad(k, colW-14)+padLeft(human(kinds[k]), 10)))
		rightLinks = append(rightLinks, link{y: len(right) - 1, open: func() { m.openClean(level[k], k) }})
	}
	if len(m.volumes) > 1 {
		right = append(right, "", m.section("Disks"))
		for _, d := range m.volumes {
			right = append(right, " "+pad(printable(d.Name), 20)+bar(d.Used(), d.Total, colW-37, t.accent, t.track)+padLeft(human(d.Free)+" free", 15))
		}
	}
	m.links = nil
	place := func(ls []link, x, y, from, to int) {
		for _, l := range ls {
			if l.y >= from && l.y < to && y+l.y-from < h {
				m.links = append(m.links, link{x: x, y: y + l.y - from, w: colW, open: l.open})
			}
		}
	}
	if m.wide() {
		place(leftLinks, 0, len(out), 0, len(left))
		place(rightLinks, colW+3, len(out), 0, len(right))
		rows := h - len(out)
		s := lipgloss.JoinHorizontal(lipgloss.Top, block(left, colW, rows), "   ", block(right, colW, rows))
		return append(out, strings.Split(s, "\n")...)
	}
	// Narrow: what can be cleaned matters more than the legend.
	place(leftLinks, 0, len(out)+7, 0, len(left))
	place(rightLinks, 0, len(out), 0, 6)
	return append(append(append(out, right[:6]...), ""), left...)
}

func (m *model) segments() (segs []segment) {
	for i, s := range m.res.Cats {
		segs = append(segs, segment{s, m.theme.cats[i], "█"})
	}
	return append(segs, segment{m.unseen(), m.theme.dim, "░"}, segment{m.volume.Free, m.theme.track, "·"})
}

// clickBar opens the category at a cell of the bar over the overview.
func (m *model) clickBar(x int) {
	for i, end := range segmentEnds(m.segments(), m.w-2) {
		if x < end {
			if x >= 0 && i < int(scan.NumCats) {
				m.openKind(scan.Category(i))
			}
			return
		}
	}
}

// viewKind lists what uses the space of one category, and what of it can go.
func (m *model) viewKind(w int) []string {
	t := m.theme
	y := headerHeight + m.stripHeight()
	title := " " + fg(t.dim, "Overview › ") + fg(t.cats[m.kind], "██") + " " + bold(t.text, m.kind.String()) + "  " + fg(t.dim, human(m.inTotal))
	if x := w - 9; len(m.marked) > 0 && !m.working {
		title = pad(title, x) + m.button("Clean", "c", x, y)
	}
	about := "Mark with space what you want to clean, then press c."
	// A scan by an older admin scanner does not say of which kind small files are.
	if missing := m.res.Cats[m.kind] - m.inTotal; m.oldScan() && missing > scan.BigFile {
		about = "Without " + human(missing) + " in small files: update the admin scanner (see README)"
	}
	about = " " + fg(t.dim, about)
	if r := m.current(); r != nil && r.node != nil && r.node.Size == r.size && !m.working {
		const label = "x  To trash"
		x := w - len(label) - 4
		about = pad(about, x) + m.button(label, "x", x, y+1)
	}
	out := []string{title, about}
	if len(m.inRows) == 0 {
		return append(out, "", fg(t.dim, "  Nothing over 1 MB."))
	}
	from, to := m.window(len(m.inRows))
	for i := from; i < to; i++ {
		r := m.inRows[i]
		size := padLeft(human(r.size), 9)
		s := ""
		switch {
		case r.part != "":
			s = m.box(r) + " " + bold(t.text, pad(r.part, 26)+size)
		case r.node != nil:
			name := printable(m.short(r.node.Path()))
			if r.node.Dir {
				name += string(filepath.Separator)
			}
			s = "        " + size + "  " + tail(name, w-22)
		default:
			f := r.items[0]
			s = "  " + m.box(r) + " " + m.badge(r.level) + " " + size + "  " + m.titleAndPath(f, w-22)
		}
		out = append(out, m.line(i == m.cur[m.tab].at, s, w))
	}
	return out
}

// titleAndPath names one thing and where it is, in w cells.
func (m *model) titleAndPath(f *rules.Finding, w int) string {
	s := printable(f.Title)
	flag := m.flag(f)
	if room := w - ansi.StringWidth(s) - len(flag) - 2; room > 8 {
		s += "  " + fg(m.theme.dim, tail(printable(m.short(f.Path)), room))
	}
	return s + fg(m.theme.dim, flag)
}

func (m *model) viewKindHint() []string {
	r := m.current()
	if r == nil {
		return nil
	}
	t, w := m.theme, m.hintWidth()
	text := func(out []string, c color.Color, s string) []string {
		for _, l := range wrap(s, w) {
			out = append(out, fg(c, l))
		}
		return out
	}
	switch {
	case r.part == partClean:
		out := text([]string{bold(t.text, r.part) + "  " + fg(t.dim, human(r.size)), ""}, t.text,
			"The parts of "+m.kind.String()+" that the Clean up tab offers too. Press space here to mark all of them.")
		var sums [rules.NumLevels]int64
		for _, f := range r.items {
			sums[f.Level()] += m.kindsOf(f)[m.kind]
		}
		return append(append(out, ""), m.bars(sums, w)...)
	case r.part == partTool:
		return text([]string{bold(t.text, r.part) + "  " + fg(t.dim, human(r.size)), ""}, t.text,
			"Docker, virtual machines, simulators and system parts. Each line shows the command to use.")
	case r.part == partRest:
		return text([]string{bold(t.text, r.part) + "  " + fg(t.dim, human(r.size)), ""}, t.text,
			"Needed, in use, or unknown to diskwise, so Clean up does not offer it. If you know that you do not need one, x moves it to the trash.")
	case r.node != nil:
		note := "Not in Clean up: needed, in use, or unknown to diskwise. x moves it to the trash."
		if r.node.Size != r.size {
			note = human(r.size) + " in this folder, without the lines above, are " + m.kind.String() + ". Press enter to see what is inside."
		}
		return append(text(nil, t.warning, note), append([]string{""}, m.viewNodeHint(r.node)...)...)
	}
	return m.viewFinding()
}

func (m *model) oldScan() bool { return m.freed+m.trashed == 0 && !m.res.Root.HasKinds() }

func (m *model) wholeDisks() bool {
	for _, r := range m.roots {
		found := false
		for _, v := range m.volumes {
			found = found || v.Path == r
		}
		if !found {
			return false
		}
	}
	return true
}

func (m *model) badge(l rules.Level) string { return bold(m.theme.level(l), fmt.Sprint(int(l))) }

func (m *model) levelSums() (sums [rules.NumLevels]int64) {
	for _, f := range m.finds {
		sums[f.Level()] += f.Size()
	}
	return sums
}

// kindSums is how much of each category can be cleaned here.
func (m *model) kindSums() (sums [scan.NumCats]int64) {
	for _, f := range m.finds {
		if f.Selectable() {
			for k, s := range m.kindsOf(f) {
				sums[k] += s
			}
		}
	}
	return sums
}

// levelBars shows how much each level frees.
func (m *model) levelBars(w int) []string { return m.bars(m.levelSums(), w) }

func (m *model) bars(sums [rules.NumLevels]int64, w int) (out []string) {
	most := slices.Max(sums[rules.Leftovers:])
	for l := rules.Leftovers; l < rules.NumLevels; l++ {
		out = append(out, " "+m.badge(l)+" "+pad(l.String(), 11)+bar(sums[l], most, w-25, m.theme.level(l), m.theme.track)+padLeft(human(sums[l]), 10))
	}
	return out
}

func (m *model) short(p string) string {
	if parts, ok := scan.Below(p, m.user.Home); ok {
		return filepath.Join(append([]string{"~"}, parts...)...)
	}
	return p
}

// row highlights the selected line; the marker works without color.
func (m *model) line(selected bool, s string, w int) string {
	if !selected {
		return pad("  "+s, w)
	}
	return m.solid(pad("› "+ansi.Strip(s), w))
}

func (m *model) solid(s string) string {
	return lipgloss.NewStyle().Foreground(m.theme.text).Background(m.theme.selBG).Bold(true).Render(s)
}

// pick highlights the selected line of the overview.
func (m *model) pick(s string) string {
	return m.solid("›" + strings.TrimPrefix(ansi.Strip(s), " "))
}

func (m *model) window(n int) (int, int) {
	top := m.cur[m.tab].top
	return top, min(n, top+m.listHeight())
}

// place names a folder; the joined view of several disks has no path.
func (m *model) place(n *scan.Node) string {
	if n.Name == "" {
		return "All scanned disks"
	}
	return m.short(n.Path())
}

func (m *model) viewExplore(w int) []string {
	t, d := m.theme, m.dir
	out := []string{
		" " + bold(t.text, tail(printable(m.place(d)), w-2)),
		" " + fg(t.dim, fmt.Sprintf("%s · %s files", human(d.Size), count(d.Files))),
	}
	if d.SmallCount > 0 {
		out[1] += fg(t.dim, fmt.Sprintf(" · %s small files here use %s", count(d.SmallCount), human(d.SmallSize)))
	}
	if len(d.Children) == 0 {
		return append(out, "", fg(t.dim, "  No folders or files over 1 MB here."))
	}
	barW := max(8, w/4)
	from, to := m.window(len(d.Children))
	for i := from; i < to; i++ {
		c := d.Children[i]
		name := printable(c.Name)
		if c.Dir {
			name += "/"
		}
		if c.Unreadable {
			name += " (not readable)"
		}
		s := padLeft(human(c.Size), 9) + " " + bar(c.Size, d.Size, barW, t.accent, t.track) + padLeft(pct(c.Size, d.Size), 5) + "  " + name
		out = append(out, m.line(i == m.cur[m.tab].at, s, w))
	}
	return out
}

func (m *model) viewBig(w int) []string {
	t := m.theme
	out := []string{" " + bold(t.text, "Largest single files"), " " + fg(t.dim, "Size on disk, last change, place")}
	if len(m.big) == 0 {
		return append(out, "", fg(t.dim, "  No files over 1 MB here."))
	}
	from, to := m.window(len(m.big))
	for i := from; i < to; i++ {
		n := m.big[i]
		s := padLeft(human(n.Size), 9) + "  " + pad(ago(n.Newest), 14) + " " + tail(printable(m.short(n.Path())), w-28)
		out = append(out, m.line(i == m.cur[m.tab].at, s, w))
	}
	return out
}

func (m *model) viewClean(w int) []string {
	t := m.theme
	var marked int64
	for f := range m.marked {
		marked += f.Size()
	}
	// The first line is a slider: each step includes the ones before it.
	y := headerHeight + m.stripHeight()
	slider := " " + fg(t.dim, "◀ ")
	m.buttons = append(m.buttons, link{x: 0, y: y, w: 3, key: "left"})
	for l := rules.Leftovers; l <= rules.MaxCleaned; l++ {
		m.buttons = append(m.buttons, link{x: ansi.StringWidth(slider), y: y, w: 3, key: levelKey + fmt.Sprint(int(l))})
		if l <= m.level {
			slider += bold(t.level(l), "●"+fmt.Sprint(int(l)))
		} else {
			slider += fg(t.dim, "○"+fmt.Sprint(int(l)))
		}
		if l < rules.MaxCleaned {
			slider += fg(t.track, "──")
		}
	}
	m.buttons = append(m.buttons, link{x: ansi.StringWidth(slider), y: y, w: 3, key: "right"})
	slider += fg(t.dim, " ▶  ") + bold(t.text, human(marked)) + fg(t.dim, fmt.Sprintf(" marked, %d items", len(m.marked)))
	if len(m.marked) > 0 && !m.working {
		if x := w - 9; ansi.StringWidth(slider) < x {
			slider = pad(slider, x) + m.button("Clean", "c", x, y)
		}
	}
	about := "Choose with ← → how deep to clean, or mark single lines."
	if m.level > 0 {
		about = "Up to " + m.level.String() + ": " + m.level.About()
	}
	if m.typing || m.filter != "" {
		about = "Filter: " + m.filter
		if m.typing {
			about += "▏"
		}
	}
	out := []string{slider, " " + fg(t.dim, about)}
	if len(m.rowList) == 0 {
		return append(out, "", fg(t.dim, "  Nothing over 10 MB to clean up here."))
	}
	from, to := m.window(len(m.rowList))
	for i := from; i < to; i++ {
		r := m.rowList[i]
		box := m.box(r)
		size := padLeft(human(sizeOf(r.items)), 9)
		s := ""
		switch {
		case r.title == "":
			arrow := "▾"
			if m.closed[r.level] && m.filter == "" {
				arrow = "▸"
			}
			s = box + " " + bold(t.level(r.level), fmt.Sprintf("%s %d %-13s", arrow, int(r.level), r.level)) + bold(t.text, size)
		case !r.one:
			arrow := "▸"
			if m.open[r.title] || m.filter != "" {
				arrow = "▾"
			}
			s = "  " + box + " " + size + "  " + arrow + " " + m.chip(r) + printable(r.title) + fg(t.dim, fmt.Sprintf(" ×%d", len(r.items)))
		case r.child:
			s = "      " + box + " " + size + "  " + tail(printable(m.short(r.items[0].Path)), w-25-len(m.flag(r.items[0]))) + fg(t.dim, m.flag(r.items[0]))
		default:
			s = "  " + box + " " + size + "    " + m.chip(r) + m.titleAndPath(r.items[0], w-23)
		}
		out = append(out, m.line(i == m.cur[m.tab].at, s, w))
	}
	return out
}

// box shows how much of a line is marked.
func (m *model) box(r row) string {
	n, can := 0, false
	for _, f := range r.items {
		can = can || f.Selectable()
		if m.marked[f] {
			n++
		}
	}
	switch {
	case !can:
		return "   "
	case n == len(r.items):
		return "[x]"
	case n > 0:
		return "[-]"
	}
	return "[ ]"
}

// chip is the color of the category that most of a line belongs to.
func (m *model) chip(r row) string {
	var sum [scan.NumCats]int64
	for _, f := range r.items {
		for k, s := range m.kindsOf(f) {
			sum[k] += s
		}
	}
	most := 0
	for k := range sum {
		if sum[k] > sum[most] {
			most = k
		}
	}
	return fg(m.theme.cats[most], "■") + " "
}

// flag says why a level does not mark something.
func (m *model) flag(f *rules.Finding) string {
	switch {
	case f.InUse != "":
		return " (in use)"
	case f.Selectable() && f.Recent():
		return " (recent)"
	}
	return ""
}

func (m *model) hint(in rules.Info, size int64) []string {
	t, w := m.theme, m.hintWidth()
	var out []string
	part := func(label, text string) {
		if m.wide() {
			out = append(out, "", bold(t.dim, label))
			for _, l := range wrap(text, w) {
				out = append(out, fg(t.text, l))
			}
			return
		}
		for i, l := range wrap(text, w-17) {
			if i > 0 {
				label = ""
			}
			out = append(out, " "+bold(t.dim, pad(label, 16))+fg(t.text, l))
		}
	}
	part("What it is", in.What)
	part("Download again?", in.Again.Text(human(size)))
	part("If you lose it", in.Lose)
	part("Get it back", in.Back)
	return out
}

func (m *model) levelLine(l rules.Level) string {
	if l == rules.NoLevel {
		return bold(m.theme.critical, "✕ Keep this")
	}
	return bold(m.theme.level(l), fmt.Sprintf("Level %d: %s", int(l), l))
}

func (m *model) viewFinding() []string {
	if m.current() == nil {
		return nil
	}
	t, w := m.theme, m.hintWidth()
	r := *m.current()
	size := human(sizeOf(r.items))
	if r.title == "" {
		out := []string{bold(t.level(r.level), fmt.Sprintf("Level %d: %s", int(r.level), r.level)) + "  " + fg(t.dim, size), ""}
		for _, l := range wrap(r.level.About(), w) {
			out = append(out, fg(t.text, l))
		}
		out = append(out, "", bold(t.dim, "All levels"))
		return append(out, m.levelBars(w)...)
	}
	f := r.items[0]
	out := []string{bold(t.text, printable(f.Title)) + "  " + fg(t.dim, size), m.levelLine(f.Level())}
	for k := range scan.NumCats { // where it is in the overview
		var s int64
		for _, f := range r.items {
			s += m.kindsOf(f)[k]
		}
		if s >= scan.BigFile {
			out = append(out, fg(t.cats[k], "■")+" "+fg(t.dim, k.String()+" "+human(s)))
		}
	}
	if !m.wide() {
		return append(out, m.hint(f.Info, sizeOf(r.items))...)
	}
	out = append(out, "")
	if r.one {
		for _, l := range wrap(printable(m.short(f.Path)), w) {
			out = append(out, fg(t.dim, l))
		}
		out = append(out, fg(t.dim, "Last change: "+ago(f.Newest())))
	} else {
		out = append(out, fg(t.dim, fmt.Sprintf("%d places. Press enter to see them.", len(r.items))))
	}
	if r.one && f.InUse != "" {
		out = append(out, fg(t.warning, "In use by "+printable(f.InUse)+": quit it to clean this."))
	} else if r.one && f.Selectable() && f.Recent() {
		out = append(out, fg(t.warning, "Changed in the last 2 days, so levels skip it."))
	}
	if r.one && f.Note != "" {
		out = append(out, "")
		for _, l := range wrap(printable(f.Note), w) {
			out = append(out, fg(t.warning, l))
		}
	}
	out = append(out, m.hint(f.Info, sizeOf(r.items))...)
	how := "Deletes it for good."
	switch {
	case !f.Selectable():
		return out
	case f.Cmd != nil:
		how = "Runs: " + strings.Join(f.Cmd, " ")
	case f.Trashes():
		how = "Moves it to the trash. The space is free after you empty the trash."
	case !f.Whole:
		how = "Deletes the contents for good and keeps the folder."
	}
	out = append(out, "", bold(t.dim, "What cleaning does"))
	for _, l := range wrap(how, w) {
		out = append(out, fg(t.text, l))
	}
	return out
}

func (m *model) viewNodeHint(n *scan.Node) []string {
	if n == nil {
		return nil
	}
	t, w := m.theme, m.hintWidth()
	p := n.Path()
	out := []string{bold(t.text, printable(n.Name)) + "  " + fg(t.dim, human(n.Size))}
	meta := "Last change: " + ago(n.Newest)
	if n.Dir {
		meta += " · " + count(n.Files) + " files"
	}
	in, exact := rules.Explain(p, m.user.Home)
	if in.Title == "" {
		out = append(out, fg(t.dim, meta), "")
		for _, l := range wrap("No hint for this one. Look inside before you remove it.", w) {
			out = append(out, fg(t.dim, l))
		}
		return out
	}
	if exact {
		out = append(out, m.levelLine(in.Level()), fg(t.dim, meta))
	} else {
		out = append(out, fg(t.dim, meta), fg(t.dim, "Part of: ")+bold(t.text, in.Title))
	}
	return append(out, m.hint(in, n.Size)...)
}

func (m *model) viewCharts(h int) []string {
	t := m.theme
	colW := m.w - 2
	if m.wide() {
		colW = (m.w - 5) / 2
	}
	chart := func(title string, n int, get func(int) (string, int64, color.Color)) []string {
		out := []string{m.section(title)}
		var top, total int64
		for i := range n {
			_, v, _ := get(i)
			top = max(top, v)
			total += v
		}
		for i := range n {
			label, v, c := get(i)
			out = append(out, " "+pad(label, 27)+bar(v, top, colW-45, c, t.track)+padLeft(human(v), 10)+padLeft(pct(v, total), 6))
		}
		return out
	}
	kinds := chart("By kind", int(scan.NumCats), func(i int) (string, int64, color.Color) {
		return scan.Category(i).String(), m.res.Cats[i], t.cats[i]
	})
	ages := chart("By last change", len(scan.AgeLabels), func(i int) (string, int64, color.Color) {
		return scan.AgeLabels[i], m.res.Ages[i], t.accent
	})
	exts := chart("By file extension", min(len(m.res.Exts), 20), func(i int) (string, int64, color.Color) {
		e := m.res.Exts[i]
		return pad(e.Ext, 12) + count(e.Count), e.Size, t.accent
	})
	left := append(append(kinds, ""), ages...)
	if m.freed+m.trashed > 0 {
		left = append(left, "", " "+fg(t.dim, "Ages and extensions show the scan before cleaning. Press r to update."))
	}
	if !m.wide() {
		return append(append(left, ""), exts...)
	}
	s := lipgloss.JoinHorizontal(lipgloss.Top, block(left, colW, h), "   ", block(exts, colW, h))
	return strings.Split(s, "\n")
}

func (m *model) viewConfirm(h int) []string {
	t := m.theme
	var del, trash, down int64
	for _, j := range m.pending {
		if j.again == rules.Download || j.again == rules.Both {
			down += j.size
		}
		if j.trash {
			trash += j.size
		} else {
			del += j.size
		}
	}
	out := []string{""}
	if m.stripHeight() > 0 {
		out = m.viewStrip()
	}
	out = append(out, m.section(fmt.Sprintf("Clean %d items, %s?", len(m.pending), human(del+trash))), "")
	if del > 0 {
		out = append(out, " "+fg(t.critical, "✕ "+human(del)+" is deleted for good"))
	}
	if trash > 0 {
		out = append(out, " "+fg(t.serious, "! "+human(trash)+" moves to the trash; the space is free after you empty it"))
	}
	if down > 0 {
		out = append(out, " "+fg(t.warning, "↓ up to "+human(down)+" of this must be downloaded again if you need it"))
	}
	out = append(out, " "+fg(t.dim, "Quit the apps that use these files first."))
	if m.pending[0].lose != "" {
		for _, l := range wrap("If you lose it: "+m.pending[0].lose, m.w-2) {
			out = append(out, " "+fg(t.warning, l))
		}
	}
	out = append(out, "")
	room := max(1, h-len(out)-2)
	for i, j := range m.pending {
		if i == room {
			out = append(out, fg(t.dim, fmt.Sprintf("   and %d more", len(m.pending)-i)))
			break
		}
		how, c := "delete", t.critical
		if j.trash {
			how, c = "trash", t.serious
		} else if j.cmd != nil {
			how = "command"
		}
		what := m.short(j.paths[0])
		if j.cmd != nil {
			what = strings.Join(j.cmd, " ")
		}
		out = append(out, " "+fg(c, pad(how, 9))+padLeft(human(j.size), 9)+"  "+tail(printable(what), m.w-24))
	}
	y := headerHeight + len(out) + 1
	return append(out, "", " "+m.button("y  Clean now", "y", 1, y)+"   "+m.button("n  Cancel", "n", 18, y))
}

func (m *model) viewVolumes() []string {
	out := []string{"", m.section("Which disks do you want to scan?"), " " + fg(m.theme.dim, "Mark one or more with space, then press enter."), ""}
	for i, v := range m.volumes {
		box := "[ ] "
		if m.picked[v.Path] {
			box = "[x] "
		}
		s := box + pad(printable(v.Name), 22) + bar(v.Used(), v.Total, 24, m.theme.accent, m.theme.track) + padLeft(human(v.Free), 10) + " free of " + human(v.Total)
		out = append(out, m.line(i == m.volCur.at, s, m.w))
	}
	return out
}

func (m *model) viewHelp() []string {
	out := []string{"", m.section("Keys"), ""}
	for _, k := range [][2]string{
		{"1-5, tab", "switch tabs"}, {"↑ ↓, j k", "move"}, {"→ ←", "open a folder, go up"}, {"click", "select a line; click it again to open it; click [ ] to mark it"},
		{"← →", "in Clean up: choose how deep to clean, level 1 to 4"},
		{"space", "mark or unmark a line, a group or a whole level"}, {"enter", "open a group or folder"}, {"e", "show the item in Explore"}, {"/", "filter the clean-up list"}, {"c", "clean what is marked (asks first)"},
		{"x", "move the selected file or folder to the trash (asks first)"}, {"o", "show in the file manager"},
		{"v", "choose the disks to scan"}, {"r", "scan again"}, {"u", "update diskwise, when there is a new version"}, {"q", "quit"},
	} {
		out = append(out, "  "+bold(m.theme.text, pad(k[0], 12))+fg(m.theme.dim, k[1]))
	}
	return append(out, "", " "+fg(m.theme.dim, "Sizes are space on disk, 1 GB = 1,000,000,000 bytes. Copies that share data (APFS clones)"),
		" "+fg(m.theme.dim, "count in full, so cleaning them can free less than shown."))
}
