// Package ui is the terminal interface.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"diskwise/internal/clean"
	"diskwise/internal/rules"
	"diskwise/internal/scan"
	"diskwise/internal/update"
)

const (
	tabOverview = iota
	tabExplore
	tabClean
	tabBig
	tabCharts
	numTabs
)

var tabNames = [numTabs]string{"Overview", "Explore", "Clean up", "Big files", "Charts"}

type overlay int

const (
	overlayNone overlay = iota
	overlayConfirm
	overlayHelp
	overlayVolumes
)

// levelKey and a number stand for a click on a level.
const levelKey = "level "

// updateKey stands for a click on the new version.
const updateKey = "update"

type cursor struct{ at, top int }

// move changes the position and keeps it inside n rows and the window.
func (c *cursor) move(by, n, height int) {
	c.at = max(0, min(c.at+by, n-1))
	if c.at < c.top {
		c.top = c.at
	}
	if height > 0 && c.at >= c.top+height {
		c.top = c.at - height + 1
	}
	c.top = max(0, min(c.top, max(0, n-height)))
}

type job struct {
	title string
	size  int64
	trash bool
	purge bool   // empties the trash
	lose  string // what happens without it, for one that no rule offers
	cmd   []string
	again rules.Again
	paths []string // measured again afterwards
	run   func(clean.User) error
	kinds [scan.NumCats]int64
	gone  int64 // what it cleaned
	err   error
}

type model struct {
	w, h  int
	theme theme
	user  clean.User
	roots []string

	progs   []*scan.Progress
	cancel  context.CancelFunc
	started time.Time
	scanID  int
	res     *scan.Result
	volume  scan.Volume
	volumes []scan.Volume
	err     error

	tab     int
	cur     [numTabs]cursor
	dir     *scan.Node
	finds   []*rules.Finding
	marked  map[*rules.Finding]bool
	level   rules.Level // everything up to here was marked at once
	rowList []row
	open    map[string]bool // unfolded groups
	closed  map[rules.Level]bool
	filter  string
	typing  bool // the filter is being typed
	big     []*scan.Node
	links   []link // what the overview on screen can open
	link    int    // the selected one
	kind    scan.Category
	inKind  bool // the overview shows what uses the space of kind
	inRows  []row
	inTotal int64 // space of kind, with places too small to list
	freed   int64
	trashed int64

	overlay overlay
	volCur  cursor
	picked  map[string]bool // disks marked in the disk list
	buttons []link          // on screen now
	pending []job
	jobs    []job // the running or last cleanup
	at      int   // the running one of jobs
	free    int64 // free space when it started
	working bool
	live    live
	status  string
	failed  bool

	up       *update.Updater
	latest   string // a newer version, when there is one
	checked  bool   // latest is known
	updating bool   // the user wants latest
	reopen   func() // what to open after the first scan
}

// link is a line of the overview that opens something.
type link struct {
	x, y, w int
	open    func()
	key     string // a button presses this key instead
}

type (
	tickMsg    int
	scannedMsg struct {
		id    int
		res   *scan.Result
		finds []*rules.Finding
		big   []*scan.Node
		vol   scan.Volume
		vols  []scan.Volume
		err   error
	}
	cleanedMsg struct {
		job   job
		err   error
		fresh map[string]*scan.Node
		vol   scan.Volume
	}
	openedMsg struct{ err error }
	latestMsg struct {
		version string
		err     error
	}
	checkMsg struct{} // time to look for a new version
)

// Run starts the interface. Without roots it asks which disks to scan, unless
// there is only one. It reports whether the user asked to update the app.
func Run(roots []string, u clean.User, up *update.Updater) (bool, error) {
	m := newModel(roots, u)
	m.up = up
	if !m.loadScreen() && len(roots) == 0 {
		m.volumes = scan.Volumes()
		m.roots = []string{scan.SystemRoot()}
		if len(m.volumes) > 1 {
			m.pickDisks()
		}
	}
	_, err := tea.NewProgram(m).Run()
	if m.cancel != nil {
		m.cancel()
	}
	if m.updating {
		err = errors.Join(err, m.saveScreen())
	}
	return m.updating, err
}

func newModel(roots []string, u clean.User) *model {
	return &model{roots: roots, user: u, theme: newTheme(true), marked: map[*rules.Finding]bool{},
		open: map[string]bool{}, closed: map[rules.Level]bool{rules.OwnTool: true}}
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor, m.lookForUpdate()}
	if m.overlay != overlayVolumes {
		cmds = append(cmds, m.startScan())
	}
	return tea.Batch(cmds...)
}

func (m *model) lookForUpdate() tea.Cmd {
	if m.up == nil || m.up.Off() {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		v, err := m.up.Latest(ctx)
		return latestMsg{v, err}
	}
}

// startUpdate closes the app; the update then runs and starts the new one.
func (m *model) startUpdate() tea.Cmd {
	switch {
	case m.latest == "":
	case m.working:
		m.say("Wait until the cleanup is done.")
	case m.up.Managed():
		m.say("Update with: " + update.HowMise)
	default:
		m.updating = true
		return tea.Quit
	}
	return nil
}

// pickDisks opens the disk list with the current disks marked.
func (m *model) pickDisks() {
	m.overlay, m.volCur, m.picked = overlayVolumes, cursor{}, map[string]bool{}
	for _, v := range m.volumes {
		for _, r := range m.roots {
			if r == v.Path {
				m.picked[r] = true
			}
		}
	}
}

func tick(id int) tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return tickMsg(id) })
}

func (m *model) startScan() tea.Cmd {
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.started = cancel, time.Now()
	m.scanID++
	m.res, m.err, m.dir, m.finds, m.big = nil, nil, nil, nil, nil
	m.marked = map[*rules.Finding]bool{}
	m.cur = [numTabs]cursor{}
	m.freed, m.trashed, m.status, m.failed = 0, 0, "", false
	m.level, m.filter, m.typing = 0, "", false
	m.link, m.inKind, m.inRows = 0, false, nil
	progs := make([]*scan.Progress, len(m.roots))
	for i := range progs {
		progs[i] = &scan.Progress{}
	}
	m.progs = progs
	id, roots, u := m.scanID, m.roots, m.user
	return tea.Batch(tick(id), func() tea.Msg {
		msg := scannedMsg{id: id}
		if msg.res, msg.err = scan.Disks(len(roots), func(i int) (*scan.Result, error) { return scan.Best(ctx, roots[i], progs[i]) }); msg.err != nil {
			return msg
		}
		progs[0].Current.Store("Looking for things to clean up")
		msg.finds = rules.Detect(ctx, msg.res.Root, u)
		msg.big = scan.BigFiles(msg.res.Root, 300)
		msg.vol, msg.vols = scan.Capacity(roots), scan.Volumes()
		return msg
	})
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.handle(msg)
	if a := m.animate(); a != nil {
		return m, tea.Batch(cmd, a)
	}
	return m, cmd
}

func (m *model) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.move(0)
	case tea.BackgroundColorMsg:
		m.theme = newTheme(msg.IsDark())
	case tickMsg:
		if int(msg) == m.scanID && m.res == nil && m.err == nil {
			return tick(m.scanID)
		}
	case scannedMsg:
		if msg.id != m.scanID {
			return nil
		}
		m.res, m.finds, m.big, m.volume, m.volumes, m.err = msg.res, msg.finds, msg.big, msg.vol, msg.vols, msg.err
		if m.res != nil {
			m.dir = m.res.Root
			m.live = live{free: float64(m.volume.Free)}
			m.buildRows()
			if m.reopen != nil {
				m.reopen()
				m.reopen = nil
			}
			if m.res.Warning != "" {
				m.fail(errors.New(m.res.Warning))
			}
		}
	case liveMsg:
		m.live.running = false
		return m.step()
	case volumeMsg:
		m.live.asking = false
		if m.working {
			m.volume = scan.Volume(msg)
		}
	case cleanedMsg:
		return m.cleaned(msg)
	case latestMsg:
		if msg.err == nil {
			m.latest, m.checked = msg.version, true
		}
		return tea.Tick(time.Hour, func(time.Time) tea.Msg { return checkMsg{} })
	case checkMsg:
		return m.lookForUpdate()
	case openedMsg:
		if msg.err != nil {
			m.fail(msg.err)
		}
	case tea.MouseWheelMsg:
		if m.overlay == overlayNone {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.move(-3)
			case tea.MouseWheelDown:
				m.move(3)
			}
		}
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			return m.click(msg.X, msg.Y)
		}
	case tea.KeyPressMsg:
		return m.key(msg.String())
	}
	return nil
}

func (m *model) fail(err error) { m.status, m.failed = err.Error(), true }
func (m *model) say(s string)   { m.status, m.failed = s, false }

func (m *model) key(k string) tea.Cmd {
	if !m.working {
		m.jobs = nil // the result was seen
	}
	if k == "ctrl+c" {
		return tea.Quit
	}
	switch m.overlay {
	case overlayHelp:
		m.overlay = overlayNone
		return nil
	case overlayConfirm:
		switch k {
		case "y":
			m.overlay = overlayNone
			m.jobs, m.at, m.pending = m.pending, 0, nil
			return m.next()
		case "n", "esc", "q":
			m.overlay, m.pending = overlayNone, nil
		}
		return nil
	case overlayVolumes:
		switch k {
		case "up", "k":
			m.volCur.move(-1, len(m.volumes), 0)
		case "down", "j":
			m.volCur.move(1, len(m.volumes), 0)
		case "enter":
			var roots []string
			for _, v := range m.volumes {
				if m.picked[v.Path] {
					roots = append(roots, v.Path)
				}
			}
			if roots == nil { // nothing marked: take the selected line
				roots = []string{m.volumes[m.volCur.at].Path}
			}
			m.overlay, m.roots = overlayNone, roots
			return m.startScan()
		case "space", " ":
			p := m.volumes[m.volCur.at].Path
			m.picked[p] = !m.picked[p]
		case "a":
			for _, v := range m.volumes {
				m.picked[v.Path] = true
			}
		case "esc", "v", "q":
			if m.res == nil && m.progs == nil {
				return tea.Quit // nothing was scanned yet
			}
			m.overlay = overlayNone
		}
		return nil
	}

	if m.typing {
		switch {
		case k == "enter":
			m.typing = false
		case k == "esc":
			m.typing, m.filter = false, ""
		case k == "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		case k == "space":
			m.filter += " "
		case len([]rune(k)) == 1:
			m.filter += k
		}
		m.buildRows()
		m.cur[tabClean] = cursor{}
		m.move(0)
		return nil
	}
	switch k {
	case "q":
		if m.working {
			m.say("A cleanup is running. Wait for it, or press ctrl+c to quit now.")
			return nil
		}
		return tea.Quit
	case "u", updateKey:
		return m.startUpdate()
	case "?":
		m.overlay = overlayHelp
		return nil
	case "tab":
		m.tab = (m.tab + 1) % numTabs
		m.move(0)
		return nil
	case "shift+tab":
		m.tab = (m.tab + numTabs - 1) % numTabs
		m.move(0)
		return nil
	case "1", "2", "3", "4", "5":
		m.tab = int(k[0] - '1')
		m.move(0)
		return nil
	case "r", "v":
		if m.working {
			m.say("Wait until the cleanup is done.")
			return nil
		}
		if k == "r" {
			return m.startScan()
		}
		if m.volumes == nil {
			m.volumes = scan.Volumes()
		}
		m.pickDisks()
		return nil
	}
	if m.res == nil {
		return nil
	}
	if l, ok := strings.CutPrefix(k, levelKey); ok {
		m.setLevel(rules.Level(l[0] - '0'))
		return nil
	}
	if m.tab == tabOverview && !m.inKind {
		switch k {
		case "up", "k":
			m.link = max(0, m.link-1)
		case "down", "j":
			m.link = min(m.link+1, len(m.links)-1)
		case "enter", "right", "l":
			if m.link < len(m.links) {
				m.links[m.link].open()
			}
		}
		return nil
	}
	page := max(1, m.listHeight()-1)
	switch k {
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup", "ctrl+u":
		m.move(-page)
	case "pgdown", "ctrl+d":
		m.move(page)
	case "home", "g":
		m.move(-m.rows())
	case "end", "G":
		m.move(m.rows())
	case "o":
		if n := m.selected(); n != nil {
			return m.show(n.Path())
		}
	case "x":
		m.askTrash()
	case "enter", "right", "l":
		switch m.tab {
		case tabExplore:
			if n := m.selected(); n != nil && n.Dir {
				m.dir, m.cur[tabExplore] = n, cursor{}
			}
		case tabBig:
			m.explore(m.selected())
		case tabClean:
			if k == "enter" {
				m.fold()
			} else {
				m.setLevel(m.level + 1)
			}
		case tabOverview:
			m.explore(m.selected())
		}
	case "left", "h", "backspace":
		if m.tab == tabExplore && m.dir.Parent != nil {
			m.explore(m.dir)
		} else if m.tab == tabOverview {
			m.inKind = false
		} else if m.tab == tabClean && k != "backspace" {
			m.setLevel(m.level - 1)
		}
	case "e":
		if m.tab == tabClean {
			m.explore(m.selected())
		}
	case "/":
		if m.tab == tabClean {
			m.typing = true
		}
	case "esc":
		if m.tab == tabOverview {
			m.inKind = false
		} else if m.filter != "" {
			m.filter = ""
			m.buildRows()
			m.move(0)
		}
	case "space", " ":
		if r := m.current(); r != nil {
			m.toggle(*r)
		}
	case "c":
		m.askClean()
	}
	return nil
}

// click presses a button, opens a tab, or opens a line of the overview. In a
// list it selects a line, and opens it when it is selected already.
func (m *model) click(x, y int) tea.Cmd {
	for _, b := range m.buttons {
		if y == b.y && x >= b.x && x < b.x+b.w {
			return m.key(b.key)
		}
	}
	if m.overlay != overlayNone {
		return nil
	}
	if y == 0 {
		if t := tabAt(x); t >= 0 {
			if t == m.tab {
				m.inKind = false
			}
			m.tab = t
			m.move(0)
		}
		return nil
	}
	if m.res == nil {
		return nil
	}
	y -= headerHeight
	if m.tab == tabOverview && !m.inKind {
		if y == 1 || y == 2 {
			m.clickBar(x - 1)
			return nil
		}
		for i, l := range m.links {
			if y == l.y && x >= l.x && x < l.x+l.w {
				m.link = i
				l.open()
				break
			}
		}
		return nil
	}
	y -= m.stripHeight()
	i := m.cur[m.tab].top + y - 2 // two title lines
	if x >= m.listWidth() || y < 2 || y-2 >= m.listHeight() || i >= m.rows() {
		return nil
	}
	by := i - m.cur[m.tab].at
	m.move(by)
	if r := m.current(); r != nil && r.items != nil {
		box := 2 // where its [ ] is
		if r.child {
			box = 8
		} else if r.title != "" {
			box = 4
		}
		if x >= box && x < box+3 {
			m.toggle(*r)
			m.move(i - m.cur[m.tab].at)
			return nil
		}
	}
	if by == 0 {
		return m.key("enter")
	}
	return nil
}

// openKind lists what uses the space of a category.
func (m *model) openKind(k scan.Category) {
	m.kind, m.inKind, m.cur[tabOverview] = k, true, cursor{}
	m.buildKind()
	if len(m.inRows) > 1 {
		m.cur[tabOverview].at = 1 // the first line is a title
	}
}

// The parts of the list of a category.
const (
	partClean = "You can clean"
	partTool  = "Cleaned by its own tool"
	partRest  = "The rest"
)

// buildKind lists what can be cleaned first, and then all else.
func (m *model) buildKind() {
	m.inRows, m.inTotal = nil, 0
	skip := map[*scan.Node]bool{}
	var parts [3]row
	var lines [3][]row
	add := func(i int, r row) {
		parts[i].size += r.size
		parts[i].items = append(parts[i].items, r.items...)
		lines[i] = append(lines[i], r)
	}
	for _, f := range m.finds {
		size := m.kindsOf(f)[m.kind]
		for _, n := range f.Nodes {
			skip[n] = true
		}
		m.inTotal += size
		if size < scan.BigFile {
			continue
		}
		i := 0
		if !f.Selectable() {
			i = 1
		}
		add(i, row{level: f.Level(), title: f.Title, items: []*rules.Finding{f}, one: true, size: size})
	}
	rest, total := scan.Places(m.res.Root, m.kind, m.user.Home, skip)
	m.inTotal += total
	for _, p := range rest {
		add(2, row{title: p.Node.Name, node: p.Node, size: p.Size})
	}
	for i, name := range []string{partClean, partTool, partRest} {
		if lines[i] == nil {
			continue
		}
		sort.SliceStable(lines[i], func(a, b int) bool { return lines[i][a].size > lines[i][b].size })
		parts[i].part = name
		m.inRows = append(append(m.inRows, parts[i]), lines[i]...)
	}
}

// current is the selected line of a list with things to clean.
func (m *model) current() *row {
	switch {
	case m.tab == tabClean && len(m.rowList) > 0:
		return &m.rowList[m.cur[tabClean].at]
	case m.tab == tabOverview && m.inKind && len(m.inRows) > 0:
		return &m.inRows[m.cur[tabOverview].at]
	}
	return nil
}

// openClean shows a level of the clean-up list, or one kind of thing in it.
func (m *model) openClean(l rules.Level, title string) {
	m.tab, m.filter, m.closed[l] = tabClean, "", false
	m.buildRows()
	for i, r := range m.rowList {
		if r.level == l && r.title == title && !r.child {
			m.cur[tabClean] = cursor{}
			m.move(i)
			return
		}
	}
}

// row is a line of the clean-up list: a level, a group of similar things, or
// one thing. In the list of a category it is a part, or one thing.
type row struct {
	level rules.Level
	title string // empty for a level
	items []*rules.Finding
	one   bool // items has one thing, shown on this line
	child bool // belongs to an unfolded group

	part string     // name of a part, in the list of a category
	node *scan.Node // a place that is not in the clean-up list
	size int64      // how much of the category it holds
}

// buildRows arranges the findings by level and kind, largest kind first.
func (m *model) buildRows() {
	m.rowList = nil
	word := strings.ToLower(m.filter)
	for l := rules.Leftovers; l < rules.NumLevels; l++ {
		groups := map[string]*row{}
		var order []*row
		level := row{level: l}
		for _, f := range m.finds {
			if f.Level() != l || word != "" && !strings.Contains(strings.ToLower(f.Title+" "+f.Path), word) {
				continue
			}
			g := groups[f.Title]
			if g == nil {
				g = &row{level: l, title: f.Title}
				groups[f.Title] = g
				order = append(order, g)
			}
			g.items = append(g.items, f)
			level.items = append(level.items, f)
		}
		if level.items == nil {
			continue
		}
		m.rowList = append(m.rowList, level)
		if m.closed[l] && word == "" {
			continue
		}
		sort.SliceStable(order, func(i, j int) bool { return sizeOf(order[i].items) > sizeOf(order[j].items) })
		for _, g := range order {
			g.one = len(g.items) == 1
			m.rowList = append(m.rowList, *g)
			if !g.one && (m.open[g.title] || word != "") {
				for _, f := range g.items {
					m.rowList = append(m.rowList, row{level: l, title: g.title, items: []*rules.Finding{f}, one: true, child: true})
				}
			}
		}
	}
}

func sizeOf(fs []*rules.Finding) (n int64) {
	for _, f := range fs {
		n += f.Size()
	}
	return n
}

// fold opens or closes the level or group under the cursor.
func (m *model) fold() {
	if len(m.rowList) == 0 {
		return
	}
	r := m.rowList[m.cur[tabClean].at]
	switch {
	case r.title == "":
		m.closed[r.level] = !m.closed[r.level]
	case r.one && !r.child:
		m.explore(m.selected())
		return
	default:
		m.open[r.title] = !m.open[r.title]
		if r.child { // stay on the group that closes
			for i, x := range m.rowList {
				if x.title == r.title && !x.child {
					m.cur[tabClean].at = i
				}
			}
		}
	}
	m.buildRows()
	m.move(0)
}

// toggle marks everything on a line, or unmarks it when all is marked.
func (m *model) toggle(r row) {
	if r.items == nil {
		if r.node != nil {
			m.say("Clean up does not know this one. Press x to move it to the trash.")
		}
		return
	}
	var can []*rules.Finding
	all, busy := true, ""
	for _, f := range r.items {
		if !f.Selectable() {
			continue
		}
		if f.InUse != "" {
			busy = f.InUse
			continue
		}
		can = append(can, f)
		all = all && m.marked[f]
	}
	switch {
	case len(can) == 0 && busy != "":
		m.fail(fmt.Errorf("%s is using it; quit it and press r", busy))
	case len(can) == 0:
		m.say("Clean this with its own tool: " + r.items[0].Back)
	default:
		for _, f := range can {
			if all {
				delete(m.marked, f)
			} else {
				m.marked[f] = true
			}
		}
		m.move(1)
	}
}

// setLevel marks everything up to a level that needs no choice of its own.
func (m *model) setLevel(l rules.Level) {
	m.level = max(0, min(l, rules.MaxCleaned))
	m.marked = map[*rules.Finding]bool{}
	skipped := 0
	for _, f := range m.finds {
		if f.Auto(m.level) {
			m.marked[f] = true
		} else if f.Selectable() && f.Level() <= m.level {
			skipped++
		}
	}
	m.say("")
	if skipped > 0 {
		m.say(fmt.Sprintf("%d not marked: in use, changed in the last 2 days, or the trash itself. Mark them with space.", skipped))
	}
}

// explore opens the folder that holds n, with n selected.
func (m *model) explore(n *scan.Node) {
	if n == nil {
		return
	}
	m.tab = tabExplore
	if n.Parent == nil {
		m.dir, m.cur[tabExplore] = n, cursor{}
		return
	}
	m.dir, m.cur[tabExplore] = n.Parent, cursor{}
	for i, c := range n.Parent.Children {
		if c == n {
			m.move(i)
		}
	}
}

func (m *model) rows() int {
	switch m.tab {
	case tabOverview:
		if m.inKind {
			return len(m.inRows)
		}
	case tabExplore:
		if m.dir != nil {
			return len(m.dir.Children)
		}
	case tabClean:
		return len(m.rowList)
	case tabBig:
		return len(m.big)
	}
	return 0
}

func (m *model) move(by int) { m.cur[m.tab].move(by, m.rows(), m.listHeight()) }

func (m *model) selected() *scan.Node {
	if m.rows() == 0 {
		return nil
	}
	i := m.cur[m.tab].at
	switch m.tab {
	case tabExplore:
		return m.dir.Children[i]
	case tabClean, tabOverview:
		r := m.current()
		if r.node != nil || !r.one {
			return r.node
		}
		f := r.items[0]
		if len(f.Nodes) == 1 {
			return f.Nodes[0]
		}
		return m.res.Root.Find(f.Path)
	case tabBig:
		return m.big[i]
	}
	return nil
}

func (m *model) show(path string) tea.Cmd {
	cmd := m.user.OpenCommand(path)
	return func() tea.Msg {
		err := cmd.Run()
		var exit *exec.ExitError
		if runtime.GOOS == "windows" && errors.As(err, &exit) {
			err = nil // Explorer reports failure even when it worked
		}
		return openedMsg{err}
	}
}

func (m *model) askTrash() {
	if m.tab == tabClean || m.tab == tabCharts {
		return
	}
	n := m.selected()
	if n == nil {
		return
	}
	if r := m.current(); r != nil { // the list of a category
		if r.node == nil {
			m.say("Mark this with space, then press c to clean it.")
			if !r.items[0].Selectable() {
				m.toggle(*r) // says how
			}
			return
		}
		if n.Size != r.size {
			m.explore(n)
			m.say(printable(n.Name) + " also holds other things. Choose here what to move to the trash.")
			return
		}
	}
	if m.working {
		m.say("Wait until the cleanup is done.")
		return
	}
	p := n.Path()
	if err := m.user.Check(p); err != nil {
		m.fail(err)
		return
	}
	in, _ := rules.Explain(p, m.user.Home)
	m.pending = []job{{title: n.Name, size: n.Size, trash: true, lose: in.Lose, paths: []string{p}, kinds: scan.KindsOf(n),
		run: func(u clean.User) error { return u.Trash(p) }}}
	m.overlay = overlayConfirm
}

func (m *model) askClean() {
	if m.current() == nil {
		return
	}
	if m.working {
		m.say("Wait until the cleanup is done.")
		return
	}
	m.pending = nil
	for _, f := range m.finds {
		if !m.marked[f] {
			continue
		}
		j := job{title: f.Title, size: f.Size(), trash: f.Trashes(), purge: f.Purge, cmd: f.Cmd, again: f.Again, run: f.Clean, kinds: m.kindsOf(f)}
		for _, n := range f.Nodes {
			j.paths = append(j.paths, n.Path())
		}
		m.pending = append(m.pending, j)
	}
	// Empty the trash first, or it would take what this run moves there.
	sort.SliceStable(m.pending, func(i, j int) bool { return m.pending[i].purge && !m.pending[j].purge })
	if len(m.pending) == 0 {
		if m.tab == tabClean {
			m.say("Mark something with space first, or press → to choose a level.")
		} else {
			m.say("Mark something with space first.")
		}
		return
	}
	m.overlay = overlayConfirm
}

// next runs the job at m.at. Jobs run one at a time.
func (m *model) next() tea.Cmd {
	if m.at >= len(m.jobs) {
		m.working, m.level = false, 0
		return nil
	}
	j := m.jobs[m.at]
	m.free = m.volume.Free
	m.working = true
	if !m.failed {
		m.say(fmt.Sprintf("Cleaning %s…", printable(j.title)))
	}
	u, roots := m.user, m.roots
	return func() tea.Msg {
		msg := cleanedMsg{job: j, err: j.run(u), fresh: map[string]*scan.Node{}}
		// Measure again instead of trusting that all of it went.
		for _, p := range j.paths {
			if r, err := scan.Scan(context.Background(), p, nil); err == nil {
				msg.fresh[p] = r.Root
			}
		}
		msg.vol = scan.Capacity(roots)
		return msg
	}
}

func (m *model) cleaned(msg cleanedMsg) tea.Cmd {
	m.volume = msg.vol
	var gone int64
	for _, p := range msg.job.paths {
		n := m.res.Root.Find(p)
		if n == nil {
			continue
		}
		fresh := msg.fresh[p]
		gone += n.Size
		if fresh != nil {
			gone -= fresh.Size
		}
		for k, was := range scan.KindsOf(n) {
			m.res.Cats[k] = max(0, m.res.Cats[k]-was)
		}
		if fresh != nil {
			for k, is := range scan.KindsOf(fresh) {
				m.res.Cats[k] += is
			}
		}
		m.dropBig(n)
		for a := m.dir; a != nil; a = a.Parent {
			if a == n && n.Parent != nil {
				m.dir = n.Parent
			}
		}
		n.Replace(fresh)
		m.updateFinds(n, fresh)
	}
	m.jobs[m.at].gone, m.jobs[m.at].err = gone, msg.err
	m.at++
	if msg.job.trash {
		m.trashed += gone
	} else {
		m.freed += gone
	}
	if msg.err != nil {
		m.fail(fmt.Errorf("%s: %w", msg.job.title, msg.err))
	} else if !m.failed {
		verb := "Freed"
		if msg.job.trash {
			verb = "Moved to the trash:"
		}
		m.say(fmt.Sprintf("%s %s · %s", verb, human(gone), printable(msg.job.title)))
	}
	if m.inKind { // its nodes may be gone
		m.buildKind()
	}
	for t := range m.cur {
		saved := m.tab
		m.tab = t
		m.move(0)
		m.tab = saved
	}
	return m.next()
}

// dropBig removes files inside n from the big files list.
func (m *model) dropBig(n *scan.Node) {
	kept := m.big[:0]
	for _, b := range m.big {
		if !inside(b, n) {
			kept = append(kept, b)
		}
	}
	m.big = kept
}

func inside(n, dir *scan.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == dir {
			return true
		}
	}
	return false
}

// updateFinds points findings at the fresh measurement and drops small ones.
func (m *model) updateFinds(old, fresh *scan.Node) {
	var kept []*rules.Finding
	for _, f := range m.finds {
		touched := false
		var nodes []*scan.Node
		for _, n := range f.Nodes {
			switch {
			case n == old:
				touched = true
				if fresh != nil && fresh.Size > 0 {
					nodes = append(nodes, fresh)
				}
			case inside(n, old):
				touched = true
			default:
				nodes = append(nodes, n)
			}
		}
		if touched {
			f.Nodes = nodes
			delete(m.marked, f)
			delete(m.live.kinds, f)
			if f.Size() < rules.MinSize {
				continue
			}
		}
		kept = append(kept, f)
	}
	m.finds = kept
	rules.Sort(m.finds)
	m.buildRows()
}
