// Package rules knows common space users: what they are, what losing them
// costs, and how to clean them.
package rules

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"diskwise/internal/clean"
	"diskwise/internal/scan"
)

// MinSize is the size from which something is worth listing.
const MinSize = 10 << 20

// Finding is one cleanup opportunity.
type Finding struct {
	Info
	Path  string
	Nodes []*scan.Node // what goes away
	Note  string       // something specific to this computer
	Cmd   []string
	Env   []string // for Cmd: makes it clean this place and no other
	Whole bool
	Purge bool
	InUse string // the program that has files open in it

	shared bool
}

// Size is the space the finding uses now.
func (f *Finding) Size() (n int64) {
	for _, x := range f.Nodes {
		n += x.Size
	}
	return n
}

// Newest is the last change inside the finding, unix seconds.
func (f *Finding) Newest() (t int64) {
	for _, x := range f.Nodes {
		t = max(t, x.Newest)
	}
	return t
}

// Trashes reports whether cleaning moves to the trash instead of deleting.
func (f *Finding) Trashes() bool { return f.Risk == Careful && !f.Purge && f.Cmd == nil }

// Selectable reports whether the tool can clean this itself.
func (f *Finding) Selectable() bool { return f.Risk < Manual }

// recentDays is how long something you built or installed counts as current.
const recentDays = 2

// Recent reports whether this belongs to work of the last days.
func (f *Finding) Recent() bool {
	return f.Whole && time.Now().Unix()-f.Newest() < recentDays*86400
}

// Auto reports whether choosing a level marks this. Things in use, things you
// worked on in the last days, and the trash need a choice of their own.
func (f *Finding) Auto(l Level) bool {
	return f.Selectable() && f.Level() <= l && f.InUse == "" && !f.Purge && !f.Recent()
}

// Clean performs the cleanup.
func (f *Finding) Clean(u clean.User) error {
	if !f.Selectable() {
		return fmt.Errorf("%s must be cleaned by hand", f.Title)
	}
	if f.Cmd != nil {
		return u.Run(f.Cmd, f.Env...)
	}
	if by := f.user(openFiles()); by != "" {
		return fmt.Errorf("%s is using it; quit it first", by)
	}
	var errs []error
	for _, n := range f.Nodes {
		p := n.Path()
		if f.Whole {
			// Caches change all the time. A project folder that changed is
			// not what the user saw.
			now, err := scan.Scan(context.Background(), p, nil)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if now.Root.Newest > n.Newest {
				errs = append(errs, fmt.Errorf("%s changed after the scan; scan again first", p))
				continue
			}
		}
		switch {
		case f.Trashes():
			errs = append(errs, u.Trash(p))
		case f.Whole:
			errs = append(errs, u.Delete(p))
		default:
			errs = append(errs, u.Empty(p))
		}
	}
	return clean.Summary(errs)
}

// place turns a pattern of the catalog into a path pattern of this system.
// "~" is the home folder, {sys} the system disk, {appdata} where apps keep
// their data.
func place(p, home string) string {
	switch runtime.GOOS {
	case "darwin":
		p = strings.Replace(p, "{appdata}", "~/Library/Application Support", 1)
	case "windows":
		p = strings.Replace(p, "{appdata}", "~/AppData/Roaming", 1)
	default:
		p = strings.Replace(p, "{appdata}", "~/.config", 1)
	}
	if rest, ok := strings.CutPrefix(p, "{sys}/"); ok {
		if runtime.GOOS != "windows" {
			return "" // only Windows uses it
		}
		p = scan.SystemRoot() + rest
	}
	p = filepath.FromSlash(p)
	if p == "~" || strings.HasPrefix(p, "~"+string(filepath.Separator)) {
		return home + p[1:]
	}
	return p
}

// match compares one part of a path with a pattern.
func match(pattern, name string) bool {
	if runtime.GOOS == "windows" {
		pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	}
	ok, _ := path.Match(pattern, name)
	return ok
}

// matchPath compares a whole path with a pattern.
func matchPath(pattern, p string) bool {
	return pattern != "" && match(filepath.ToSlash(pattern), filepath.ToSlash(p))
}

// glob matches a pattern against the scanned tree, without touching the disk.
func glob(root *scan.Node, pattern string) (out []*scan.Node) {
	for _, top := range root.Tops() {
		parts, ok := below(pattern, top.Name)
		if !ok {
			continue
		}
		nodes := []*scan.Node{top}
		for _, part := range parts {
			var next []*scan.Node
			for _, n := range nodes {
				for _, c := range n.Children {
					if match(part, c.Name) {
						next = append(next, c)
					}
				}
			}
			nodes = next
		}
		out = append(out, nodes...)
	}
	return out
}

// below returns the parts of a pattern under dir. The wildcards may also
// stand for parts of dir itself.
func below(pattern, dir string) ([]string, bool) {
	sep := string(filepath.Separator)
	split := func(p string) []string { return strings.Split(strings.TrimSuffix(p, sep), sep) }
	parts, above := split(pattern), split(dir)
	if pattern == "" || len(above) > len(parts) {
		return nil, false // rules for other systems have empty patterns
	}
	for i, name := range above {
		if !match(parts[i], name) {
			return nil, false
		}
	}
	return parts[len(above):], true
}

type claims map[*scan.Node]bool

// take claims n unless it overlaps something already claimed, so that no byte
// is counted twice.
func (c claims) take(n *scan.Node) bool {
	for a := n; a != nil; a = a.Parent {
		if c[a] {
			return false
		}
	}
	for o := range c {
		for a := o.Parent; a != nil; a = a.Parent {
			if a == n {
				return false
			}
		}
	}
	c[n] = true
	return true
}

// Detect lists cleanup opportunities, largest first.
func Detect(ctx context.Context, root *scan.Node, u clean.User) []*Finding {
	var out []*Finding
	opened := make(chan map[string]string, 1)
	go func() { opened <- openFiles() }()
	taken := claims{}
	now := time.Now()

	if f := misePrune(ctx, root, u); f != nil && f.Size() >= MinSize {
		out = append(out, f)
		for _, n := range f.Nodes {
			taken[n] = true
		}
	}
	for i := range catalog {
		r := &catalog[i]
		paths := append([]string{}, r.Paths...)
		moved := ""
		if v := os.Getenv(r.Env); r.Env != "" && filepath.IsAbs(v) {
			moved = filepath.Clean(v)
			for _, p := range r.Paths {
				if strings.Contains(p, "AppData") {
					continue
				}
				// Keep the part below the cache root: _cacache, *.stage.*
				if rest, ok := cacheRest[r.Env]; ok {
					paths = append(paths, filepath.Join(moved, filepath.FromSlash(strings.TrimPrefix(p, rest))))
				} else {
					paths = append(paths, moved)
				}
			}
		}
		for _, p := range paths {
			for _, n := range glob(root, place(p, u.Home)) {
				if n.Size < MinSize || r.MinDays > 0 && now.Unix()-n.Newest < int64(r.MinDays)*86400 {
					continue
				}
				if r.Match != nil && !r.Match(n) {
					continue
				}
				if !r.Whole && !n.Dir && r.Cmd == nil {
					continue
				}
				if r.General && (n.Name == "diskwise" || strings.Contains(filepath.ToSlash(n.Path()), "/com.apple.") || known(n.Path(), u.Home)) {
					continue
				}
				if !taken.take(n) {
					continue
				}
				f := &Finding{Info: r.Info, Path: n.Path(), Nodes: []*scan.Node{n}, Whole: r.Whole, Purge: r.Purge, shared: r.Shared}
				for _, c := range r.Cmd {
					f.Cmd = append(f.Cmd, strings.ReplaceAll(c, "{drive}", scan.SystemRoot()[:1]))
				}
				if f.Cmd != nil && r.Env != "" {
					f.Env = []string{r.Env + "=" + f.Path}
				}
				switch {
				case moved == "":
				case !scan.Within(f.Path, moved):
					f.Note = fmt.Sprintf("%s now points to %s, so this older copy is probably unused.", r.Env, moved)
				case cacheRest[r.Env] == "" && !movedCache(r.Env, n):
					f.Risk, f.Cmd = Careful, nil
					f.Note = r.Env + " points here, but the folder also holds other files."
				}
				out = append(out, f)
			}
		}
	}
	findArtifacts(ctx, root, u, taken, &out)
	files := <-opened
	for _, f := range out {
		protect(f)
		f.InUse = f.user(files)
	}
	Sort(out)
	return out
}

// cacheRest gives the default cache root for variables whose rules point at
// something below it.
var cacheRest = map[string]string{
	"npm_config_cache": "~/.npm",
	"CBM_CACHE_DIR":    "~/.cache/codebase-memory-mcp",
}

func known(p, home string) bool {
	for _, r := range places {
		for _, q := range r.Paths {
			if place(q, home) == p {
				return true
			}
		}
	}
	return false
}

// Sort orders findings by size, largest first.
func Sort(fs []*Finding) {
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Size() > fs[j].Size() })
}

func misePrune(ctx context.Context, root *scan.Node, u clean.User) *Finding {
	dir := filepath.Join(u.Home, ".local", "share", "mise", "installs")
	if runtime.GOOS == "windows" {
		dir = filepath.Join(u.Home, "AppData", "Local", "mise", "installs")
	}
	if root.Find(dir) == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := u.Command(ctx, "mise", "ls", "--prunable", "--json").Output()
	if err != nil {
		return nil
	}
	var tools map[string][]struct {
		Path string `json:"install_path"`
	}
	if json.Unmarshal(out, &tools) != nil {
		return nil
	}
	f := &Finding{
		Info: Info{"Unused mise versions", "Tool versions that no mise config on this computer asks for.",
			"A project whose config mise has not seen yet needs mise install again.", "mise install", Rebuild, Download},
		Path: dir, Cmd: []string{"mise", "prune", "--yes"},
	}
	var top []string
	for name, versions := range tools {
		for _, v := range versions {
			if n := root.Find(v.Path); n != nil && n.Dir {
				f.Nodes = append(f.Nodes, n)
			}
		}
		top = append(top, fmt.Sprintf("%s (%d)", name, len(versions)))
	}
	sort.Strings(top)
	f.Note = fmt.Sprintf("%d versions: %s", len(f.Nodes), strings.Join(top, ", "))
	return f
}

// projectArea reports whether a folder may hold the user's projects. Tools
// keep their own node_modules in hidden and system folders: not artifacts.
func projectArea(p, scanRoot, home string) bool {
	if parts, ok := scan.Below(p, home); ok {
		if len(parts) == 0 {
			return true
		}
		switch parts[0] {
		case "Library", "Applications", "go", "AppData", "scoop", "snap":
			return false
		}
		return true
	}
	if scan.Within(home, p) {
		return true
	}
	for _, ok := range []string{"/Volumes", "/mnt", "/media", "/srv"} {
		if scan.Within(p, ok) {
			return true
		}
	}
	first, ok := scan.Below(p, scan.SystemRoot())
	if !ok {
		return true // another disk
	}
	if len(first) == 0 {
		return true
	}
	switch strings.ToLower(first[0]) {
	case "opt", "usr", "system", "applications", "library", "private", "var", "etc", "windows", "program files",
		"program files (x86)", "programdata", "$recycle.bin", "recovery", "users", "home", "root", "nix", "snap", "lib", "lib64", "boot":
		return !scan.SameName(scanRoot, scan.SystemRoot()) && !scan.Within(p, "/opt") && !scan.Within(p, "/usr") && !scan.Within(p, "/System") &&
			!scan.Within(p, "/Applications") && !scan.Within(p, "/Library")
	}
	return runtime.GOOS == "windows" || !scan.SameName(scanRoot, scan.SystemRoot())
}

// toolDirs are hidden folders in which coding agents keep whole copies of a
// project (git worktrees).
var toolDirs = map[string]bool{".claude": true, ".codex": true, ".cursor": true, ".worktrees": true}

func findArtifacts(ctx context.Context, root *scan.Node, u clean.User, taken claims, out *[]*Finding) {
	var walk func(n *scan.Node, p, top string)
	add := func(f *Finding, c *scan.Node) bool {
		if f == nil || !taken.take(c) {
			return false
		}
		*out = append(*out, f)
		return true
	}
	walk = func(n *scan.Node, p, top string) {
		if ctx.Err() != nil || n.Size < MinSize || taken[n] || !projectArea(p, top, u.Home) {
			return
		}
		var names []string // of the files next to the folders, read once
		for _, c := range n.Children {
			if !c.Dir || c.Size < MinSize {
				continue
			}
			cp := filepath.Join(p, c.Name)
			if in, ok := byStructure(c); ok && c.Name != "DerivedData" && add(&Finding{Info: in, Path: cp, Nodes: []*scan.Node{c}, Whole: true}, c) {
				continue
			}
			if names == nil {
				names = list(p)
			}
			if a := matchArtifact(names, c.Name, c.Marks); a != nil && (!a.venv || onlyVenv(cp)) && add(a.finding(ctx, u, c, p), c) {
				continue
			}
			if c.Marks&scan.MarkCacheTag != 0 && add(&Finding{Info: taggedCache, Path: cp, Nodes: []*scan.Node{c}, Whole: true}, c) {
				continue
			}
			switch {
			case c.Name == "node_modules" || c.Name == "site-packages":
				// Belongs to an installed program: its parts are not projects.
			case toolDirs[c.Name] && p != u.Home:
				if w := c.Child("worktrees"); w != nil {
					walk(w, filepath.Join(cp, w.Name), top)
				} else if c.Name == ".worktrees" {
					walk(c, cp, top)
				}
			case !strings.HasPrefix(c.Name, ".") && !strings.HasSuffix(c.Name, ".app"):
				walk(c, cp, top)
			}
		}
	}
	for _, top := range root.Tops() {
		walk(top, top.Name, top.Name)
	}
}

// onlyVenv reports whether a folder holds a Python environment and nothing
// else. With "python -m venv ." the project itself is the environment.
func onlyVenv(dir string) bool {
	for _, name := range list(dir) {
		switch strings.ToLower(name) {
		case "bin", "lib", "lib64", "include", "scripts", "share", "etc", "man", "pyvenv.cfg", ".gitignore", "cachedir.tag", ".lock", ".ds_store":
		default:
			return false
		}
	}
	return true
}

func list(dir string) []string {
	entries, _ := os.ReadDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// matchArtifact finds what a folder is from its name and its neighbours.
func matchArtifact(siblings []string, name string, marks scan.Mark) *artifact {
	for i := range artifacts {
		a := &artifacts[i]
		if a.venv {
			if marks&scan.MarkVenv != 0 {
				return a
			}
			continue
		}
		if match(a.name, name) && a.marked(siblings) {
			return a
		}
	}
	return nil
}

func (a *artifact) marked(siblings []string) bool {
	found := 0
	for _, m := range a.markers {
		for _, s := range siblings {
			if match(m, s) {
				found++
				break
			}
		}
	}
	return len(a.markers) == 0 || found == len(a.markers) || found > 0 && !a.all
}

func (a *artifact) finding(ctx context.Context, u clean.User, n *scan.Node, parent string) *Finding {
	f := &Finding{Info: a.Info, Path: n.Path(), Nodes: []*scan.Node{n}, Whole: true}
	if a.generic {
		// A common name may be source: only trust that git ignores it.
		if u.Command(ctx, "git", "-C", parent, "check-ignore", "-q", "--", n.Name).Run() != nil {
			return nil
		}
		return f
	}
	tracked, err := u.Command(ctx, "git", "-C", parent, "ls-files", "-z", "--", n.Name).Output()
	if err == nil && len(tracked) > 0 {
		f.Risk = Careful
		f.Note = "Git tracks files in this folder, so it may be here on purpose."
	}
	return f
}

// release returns a finished installer or archive inside n. Builds can make
// it again, but not with the same signature, and it may be the only copy.
func release(n *scan.Node) string {
	switch strings.ToLower(filepath.Ext(n.Name)) {
	case ".ipa", ".apk", ".aab", ".dmg", ".pkg", ".msi", ".msix", ".xcarchive", ".appimage", ".deb", ".rpm":
		return n.Name
	}
	for _, c := range n.Children {
		if name := release(c); name != "" {
			return name
		}
	}
	return ""
}

// precious folders hold work of the user, also when they are inside a cache.
var precious = map[string]bool{".git": true, "LocalHistory": true, "virtualenvs": true}

func holds(n *scan.Node, names map[string]bool) string {
	for _, c := range n.Children {
		if names[c.Name] {
			return c.Name
		}
		if name := holds(c, names); name != "" {
			return name
		}
	}
	return ""
}

// protect moves findings with something valuable inside to the level that
// goes to the trash.
func protect(f *Finding) {
	if !f.Selectable() || f.Risk == Careful || f.Cmd != nil {
		return
	}
	for _, n := range f.Nodes {
		if name := release(n); name != "" && f.Again == Build {
			f.Risk = Careful
			f.Note = "Holds a finished release (" + name + "). Keep a copy if you need it."
		}
		// Downloaded packages come with .git folders of their own.
		if name := holds(n, precious); name != "" && (name != ".git" || n.Child(".git") != nil || f.Level() == Leftovers) {
			f.Risk = Careful
			f.Note = "Holds a folder named " + name + ", which may be your work."
		}
	}
}

// Explain returns the hint for a path. The bool is false when the hint is
// about a folder above it.
func Explain(p, home string) (Info, bool) {
	for q := p; ; q = filepath.Dir(q) {
		if q == home && q != p {
			return Info{}, false // "your home folder" says nothing about what is in it
		}
		if in, ok := explainExact(q, home); ok {
			return in, q == p
		}
		if q == filepath.Dir(q) {
			return Info{}, false
		}
	}
}

func explainExact(p, home string) (Info, bool) {
	base := filepath.Base(p)
	if in, ok := names[base]; ok {
		return in, true
	}
	for _, list := range [][]Rule{places, catalog} {
		for i := range list {
			if list[i].Info == derivedData {
				continue // its paths are only places to look
			}
			for _, pat := range list[i].Paths {
				if matchPath(place(pat, home), p) {
					return list[i].Info, true
				}
			}
		}
	}
	var marks scan.Mark
	if _, err := os.Lstat(filepath.Join(p, "pyvenv.cfg")); err == nil {
		marks = scan.MarkVenv
	}
	possible := marks != 0
	for i := range artifacts {
		possible = possible || !artifacts[i].venv && match(artifacts[i].name, base)
	}
	if possible {
		if a := matchArtifact(list(filepath.Dir(p)), base, marks); a != nil && !a.generic {
			return a.Info, true
		}
	}
	return Info{}, false
}
