// Package cli has the commands for scripts and AI agents.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"diskwise/internal/clean"
	"diskwise/internal/rules"
	"diskwise/internal/scan"
	"diskwise/internal/ui"
)

// Usage describes every command.
const Usage = `usage:
  diskwise [folder]            interactive app (without a folder it asks which disks)
  diskwise summary [folder]    disk usage and everything that can be cleaned
  diskwise disks               disks you can scan
  diskwise ls <folder>         sizes inside a folder, largest first
  diskwise top [folder]        largest files
  diskwise explain <path>      what a path is and what losing it means
  diskwise clean --level <1-4> clean everything up to a level
  diskwise clean <path>...     clean paths that summary lists
                               (clean only shows what it would do, unless
                               you add --yes)
  diskwise update              install the latest version (the app also does
                               this when it starts, unless DISKWISE_NO_UPDATE
                               is set)
  diskwise status              is admin scanning set up, what is unreadable

options:
  --json       print JSON
  --all-disks  with summary and clean --level: every disk, not only the
               system disk
  --fresh      scan now instead of using a scan from the last 15 minutes
  -n <number>  rows to print (default 40, 0 for all)
  --yes        with clean: really do it

levels:
  1 Leftovers  caches, logs and temporary files that come back by themselves
  2 Builds     made on this computer; costs a rebuild, no download
  3 Downloads  packages and tools; you download them again
  4 Old files  may be the only copy; goes to the trash
  Each level includes the ones before it. Things in use or changed in the last
  2 days, and the trash itself, are never picked by a level.
`

// Version is set by the release build.
var Version = "dev"

const maxAge = 15 * time.Minute

type app struct {
	ctx         context.Context
	out         io.Writer
	user        clean.User
	json, fresh bool
	yes, all    bool
	level       int
	n           int
	args        []string
	cacheDir    string
}

// Is reports whether name is a command of this package.
func Is(name string) bool {
	switch name {
	case "version", "disks", "summary", "ls", "top", "explain", "clean", "status":
		return true
	}
	return false
}

// Run executes one command.
func Run(ctx context.Context, out io.Writer, u clean.User, args []string) error {
	a := &app{ctx: ctx, out: out, user: u, n: 40}
	if d, err := os.UserCacheDir(); err == nil && !u.Sudo {
		a.cacheDir = filepath.Join(d, "diskwise")
	}
	cmd := args[0]
	for rest := args[1:]; len(rest) > 0; rest = rest[1:] {
		switch arg := rest[0]; arg {
		case "--json", "-json":
			a.json = true
		case "--fresh", "-fresh":
			a.fresh = true
		case "--all-disks":
			a.all = true
		case "--yes":
			a.yes = true
		case "-n", "--level":
			if len(rest) < 2 {
				return fmt.Errorf("%s needs a number", arg)
			}
			n, err := strconv.Atoi(rest[1])
			if err != nil || n < 0 {
				return fmt.Errorf("%s: %q is not a number", arg, rest[1])
			}
			rest = rest[1:]
			if arg == "-n" {
				a.n = n
			} else if a.level = n; n < 1 || n > int(rules.MaxCleaned) {
				return fmt.Errorf("--level goes from 1 to %d", rules.MaxCleaned)
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown option %s", arg)
			}
			p, err := filepath.Abs(arg)
			if err != nil {
				return err
			}
			// Resolve only the parent: the path itself may be a symlink.
			if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
				p = filepath.Join(dir, filepath.Base(p))
			}
			a.args = append(a.args, p)
		}
	}
	if (a.yes || a.level > 0) && cmd != "clean" {
		return errors.New("--yes and --level only work with clean")
	}
	switch cmd {
	case "version":
		_, err := fmt.Fprintln(out, "diskwise", Version)
		return err
	case "disks":
		return a.disks()
	case "summary":
		return a.summary()
	case "ls":
		return a.ls()
	case "top":
		return a.top()
	case "explain":
		return a.explain()
	case "clean":
		return a.clean()
	case "status":
		return a.status()
	}
	return fmt.Errorf("unknown command %s", cmd)
}

func (a *app) print(v any) error {
	e := json.NewEncoder(a.out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func (a *app) limit(n int) int {
	if a.n == 0 {
		return n
	}
	return min(n, a.n)
}

func (a *app) one() (string, error) {
	switch len(a.args) {
	case 0:
		return scan.SystemRoot(), nil
	case 1:
		return a.args[0], nil
	}
	return "", errors.New("give one path")
}

func (a *app) cacheFile(root string) string {
	return filepath.Join(a.cacheDir, url.PathEscape(root)+".scan")
}

func (a *app) scan(root string) (*scan.Result, error) {
	if !a.fresh && a.cacheDir != "" {
		if f, err := os.Open(a.cacheFile(root)); err == nil {
			res, err := scan.Read(f)
			f.Close()
			if err == nil && res.Age() < maxAge && res.Admin == (scan.HelperInstalled() || scan.IsAdmin()) {
				return res, nil
			}
		}
	}
	fmt.Fprintf(os.Stderr, "Scanning %s…\n", root)
	res, err := scan.Best(a.ctx, root, nil)
	if err != nil {
		return nil, err
	}
	if res.Warning != "" {
		fmt.Fprintln(os.Stderr, res.Warning)
	}
	if err := a.save(root, res); err != nil {
		fmt.Fprintln(os.Stderr, "The scan could not be kept for later:", err)
	}
	return res, nil
}

// scanAll scans several disks at once and joins them.
func (a *app) scanAll(roots []string) (*scan.Result, error) {
	parts, errs := make([]*scan.Result, len(roots)), make([]error, len(roots))
	var wg sync.WaitGroup
	for i, r := range roots {
		wg.Go(func() { parts[i], errs[i] = a.scan(r) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return scan.Join(parts), nil
}

func (a *app) save(root string, res *scan.Result) error {
	if a.cacheDir == "" {
		return nil
	}
	if err := os.MkdirAll(a.cacheDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(a.cacheDir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(scan.Write(f, res), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), a.cacheFile(root))
}

// find scans the disk of path and returns the path's node.
func (a *app) find(path string) (*scan.Result, *scan.Node, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	res, err := a.scan(scan.VolumeFor(path))
	if err != nil {
		return nil, nil, err
	}
	n := res.Root.Find(path)
	if n == nil {
		return nil, nil, fmt.Errorf("%s is not in the scan: it is new (try --fresh), a symlink, a mounted disk, or a file under 1 MB", path)
	}
	return res, n, nil
}

type findingJSON struct {
	Path       string   `json:"path"`
	Title      string   `json:"title"`
	Bytes      int64    `json:"bytes"`
	Level      int      `json:"level"`
	LevelName  string   `json:"level_name"`
	InUse      string   `json:"in_use_by,omitempty"`
	Recent     bool     `json:"recent"`
	LastChange string   `json:"last_change,omitempty"`
	What       string   `json:"what"`
	IfLost     string   `json:"if_lost"`
	GetBack    string   `json:"get_back"`
	Note       string   `json:"note,omitempty"`
	Again      string   `json:"to_have_it_again"`
	Action     string   `json:"action"`
	Command    []string `json:"command,omitempty"`
}

func action(f *rules.Finding) string {
	switch {
	case !f.Selectable():
		return "none"
	case f.Cmd != nil:
		return "command"
	case f.Trashes():
		return "trash"
	}
	return "delete"
}

func day(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Format(time.DateOnly)
}

func toJSON(f *rules.Finding) findingJSON {
	return findingJSON{f.Path, f.Title, f.Size(), int(f.Level()), f.Level().String(), f.InUse, f.Recent(), day(f.Newest()), f.What, f.Lose, f.Back, f.Note, f.Again.Word(), action(f), f.Cmd}
}

func (a *app) summary() error {
	path, err := a.one()
	if err != nil {
		return err
	}
	var res *scan.Result
	var n *scan.Node
	v := scan.VolumeOf(path)
	if a.all {
		if len(a.args) > 0 {
			return errors.New("use --all-disks without a folder")
		}
		var roots []string
		for _, d := range scan.Volumes() {
			roots = append(roots, d.Path)
		}
		if res, err = a.scanAll(roots); err != nil {
			return err
		}
		n, v = res.Root, scan.Capacity(roots)
	} else if res, n, err = a.find(path); err != nil {
		return err
	}
	var fs []*rules.Finding
	for _, f := range rules.Detect(a.ctx, res.Root, a.user) {
		if a.all || scan.Within(f.Path, path) {
			fs = append(fs, f)
		}
	}
	sums := map[string]int64{}
	for _, f := range fs {
		sums[f.Level().String()] += f.Size()
	}
	shown := fs[:a.limit(len(fs))]
	if a.json {
		cats := map[string]int64{}
		for i, s := range res.Cats {
			cats[scan.Category(i).String()] = s
		}
		list := []findingJSON{}
		for _, f := range shown {
			list = append(list, toJSON(f))
		}
		return a.print(map[string]any{
			"path": path, "scanned_at": res.Taken.Format(time.RFC3339), "admin": res.Admin,
			"disk":       map[string]int64{"total": v.Total, "used": v.Used(), "free": v.Free},
			"path_bytes": n.Size, "disk_scanned_bytes": res.Root.Size, "unreadable_folders": res.Unreadable,
			"disk_by_kind": cats, "cleanable_by_level": sums, "findings_total": len(fs), "findings": list,
		})
	}
	fmt.Fprintf(a.out, "%s: %s in %d files\n", ui.Printable(path), ui.Human(n.Size), n.Files)
	fmt.Fprintf(a.out, "Disk: %s used, %s free of %s. The scan sees %s; %d folders unreadable; admin: %v\n\n",
		ui.Human(v.Used()), ui.Human(v.Free), ui.Human(v.Total), ui.Human(res.Root.Size), res.Unreadable, res.Admin)
	for _, f := range shown {
		fmt.Fprintf(a.out, "%9s  %d %-10s %-11s %-14s %s  %s\n", ui.Human(f.Size()), int(f.Level()), f.Level(), f.Again.Word(), ui.Ago(f.Newest()), ui.Printable(f.Title), ui.Printable(f.Path))
	}
	if len(shown) < len(fs) {
		fmt.Fprintf(a.out, "%9s  and %d more (-n 0 shows all)\n", "", len(fs)-len(shown))
	}
	fmt.Fprintln(a.out)
	for l := rules.Leftovers; l < rules.NumLevels; l++ {
		fmt.Fprintf(a.out, "%9s  level %d %-10s %s\n", ui.Human(sums[l.String()]), int(l), l, l.About())
	}
	return nil
}

type nodeJSON struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	Files      int64  `json:"files"`
	Dir        bool   `json:"dir"`
	LastChange string `json:"last_change,omitempty"`
	Unreadable bool   `json:"unreadable,omitempty"`
}

func (a *app) nodes(ns []*scan.Node) error {
	ns = ns[:a.limit(len(ns))]
	if a.json {
		list := []nodeJSON{}
		for _, n := range ns {
			list = append(list, nodeJSON{n.Path(), n.Size, n.Files, n.Dir, day(n.Newest), n.Unreadable})
		}
		return a.print(list)
	}
	for _, n := range ns {
		p := ui.Printable(n.Path())
		if n.Dir {
			p += "/"
		}
		if n.Unreadable {
			p += "  (not readable)"
		}
		fmt.Fprintf(a.out, "%9s  %-14s %s\n", ui.Human(n.Size), ui.Ago(n.Newest), p)
	}
	return nil
}

func (a *app) ls() error {
	path, err := a.one()
	if err != nil {
		return err
	}
	_, n, err := a.find(path)
	if err != nil {
		return err
	}
	if !a.json {
		fmt.Fprintf(a.out, "%9s  %s (%s in %d small files)\n", ui.Human(n.Size), ui.Printable(path), ui.Human(n.SmallSize), n.SmallCount)
	}
	return a.nodes(n.Children)
}

func (a *app) top() error {
	path, err := a.one()
	if err != nil {
		return err
	}
	_, n, err := a.find(path)
	if err != nil {
		return err
	}
	return a.nodes(scan.BigFiles(n, a.limit(1<<30)))
}

func (a *app) explain() error {
	if len(a.args) != 1 {
		return errors.New("explain needs one path")
	}
	in, exact := rules.Explain(a.args[0], a.user.Home)
	if a.json && in.Title == "" {
		return a.print(map[string]any{"path": a.args[0], "known": false})
	}
	if a.json {
		return a.print(map[string]any{"path": a.args[0], "known": true, "exact": exact, "title": in.Title,
			"what": in.What, "if_lost": in.Lose, "get_back": in.Back, "level": int(in.Level()), "level_name": in.Level().String(), "to_have_it_again": in.Again.Word()})
	}
	if in.Title == "" {
		_, err := fmt.Fprintln(a.out, "No hint for this one. Look inside before you remove it.")
		return err
	}
	if !exact {
		fmt.Fprint(a.out, "Part of: ")
	}
	_, err := fmt.Fprintf(a.out, "%s (%s)\nWhat it is: %s\nDownload again? %s\nIf you lose it: %s\nGet it back: %s\n", in.Title, in.Level(), in.What, in.Again.Text("its size"), in.Lose, in.Back)
	return err
}

func (a *app) clean() error {
	if (len(a.args) == 0) == (a.level == 0) {
		return errors.New("clean needs either --level, or paths that summary lists")
	}
	a.fresh = true // never decide on old data
	byPath := map[string]*rules.Finding{}
	done := map[string]bool{}
	var fs []*rules.Finding
	places := a.args
	if a.level > 0 {
		places = []string{scan.SystemRoot()}
		if a.all {
			places = nil
			for _, v := range scan.Volumes() {
				places = append(places, v.Path)
			}
		}
	}
	var roots []string
	for _, p := range places {
		if root := scan.VolumeFor(p); !done[root] {
			done[root] = true
			roots = append(roots, root)
		}
	}
	res, err := a.scanAll(roots)
	if err != nil {
		return err
	}
	for _, f := range rules.Detect(a.ctx, res.Root, a.user) {
		byPath[f.Path] = f
		if a.level > 0 && f.Auto(rules.Level(a.level)) {
			fs = append(fs, f)
		}
	}
	// Check everything before touching anything.
	seen := map[string]bool{}
	for _, p := range a.args {
		f := byPath[p]
		switch {
		case f == nil:
			return fmt.Errorf("%s is not on the cleanup list, nothing was cleaned", p)
		case !f.Selectable():
			return fmt.Errorf("%s must be cleaned with its own tool, nothing was cleaned: %s", p, f.Back)
		case !seen[p]:
			seen[p] = true
			fs = append(fs, f)
		}
	}
	type result struct {
		findingJSON
		Done  bool   `json:"done"`
		Freed int64  `json:"removed_bytes"`
		Error string `json:"error,omitempty"`
	}
	results := []result{}
	failed := 0
	for _, f := range fs {
		r := result{findingJSON: toJSON(f)}
		if a.yes {
			before, after := f.Size(), int64(0)
			err := f.Clean(a.user)
			for _, n := range f.Nodes {
				if x, e := scan.Scan(a.ctx, n.Path(), nil); e == nil {
					after += x.Root.Size
				}
			}
			r.Done, r.Freed = err == nil, before-after
			if err != nil {
				r.Error = err.Error()
				failed++
			}
		}
		results = append(results, r)
		if !a.json {
			what := "would " + r.Action
			if a.yes {
				what = r.Action + ": removed " + ui.Human(r.Freed)
			}
			if r.Command != nil {
				what += " (" + strings.Join(r.Command, " ") + ")"
			}
			fmt.Fprintf(a.out, "%9s  %d %-10s %s  %s\n", ui.Human(r.Bytes), r.Level, r.LevelName, ui.Printable(f.Path), what)
			if r.Error != "" {
				fmt.Fprintln(a.out, "           failed:", ui.Printable(r.Error))
			}
		}
	}
	if !a.json {
		var sum int64
		for _, r := range results {
			if sum += r.Bytes; a.yes {
				sum += r.Freed - r.Bytes
			}
		}
		fmt.Fprintf(a.out, "%9s  in %d items\n", ui.Human(sum), len(results))
	}
	if a.yes && a.cacheDir != "" {
		for root := range done {
			_ = os.Remove(a.cacheFile(root)) // it shows the disk before cleaning
		}
	}
	if a.json {
		if err := a.print(results); err != nil {
			return err
		}
	} else if !a.yes {
		fmt.Fprintln(a.out, "\nNothing was changed. Add --yes to do it.")
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d failed", failed, len(fs))
	}
	return nil
}

func (a *app) disks() error {
	vs := scan.Volumes()
	if a.json {
		list := []map[string]any{}
		for _, v := range vs {
			list = append(list, map[string]any{"name": v.Name, "path": v.Path, "total": v.Total, "used": v.Used(), "free": v.Free})
		}
		return a.print(list)
	}
	for _, v := range vs {
		fmt.Fprintf(a.out, "%-24s %9s used %9s free of %9s  %s\n", ui.Printable(v.Name), ui.Human(v.Used()), ui.Human(v.Free), ui.Human(v.Total), ui.Printable(v.Path))
	}
	return nil
}

func (a *app) status() error {
	res, err := a.scan(scan.SystemRoot())
	if err != nil {
		return err
	}
	list := scan.Unreadables(res.Root)
	v := scan.VolumeOf(scan.SystemRoot())
	if a.json {
		return a.print(map[string]any{"helper_installed": scan.HelperInstalled(), "admin": res.Admin, "used_bytes": v.Used(),
			"scanned_bytes": res.Root.Size, "unreadable_total": len(list), "unreadable": list[:a.limit(len(list))]})
	}
	fmt.Fprintf(a.out, "Admin scanner installed: %v\nLast scan used admin rights: %v\nDisk used %s, scan sees %s, difference %s\nUnreadable folders: %d\n",
		scan.HelperInstalled(), res.Admin, ui.Human(v.Used()), ui.Human(res.Root.Size), ui.Human(v.Used()-res.Root.Size), len(list))
	for _, p := range list[:a.limit(len(list))] {
		fmt.Fprintln(a.out, " ", ui.Printable(p))
	}
	return nil
}
