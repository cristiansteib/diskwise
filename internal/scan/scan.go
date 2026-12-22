// Package scan walks a file system concurrently and builds a size tree.
package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// BigFile is the size from which a file gets its own node. Smaller files are
// folded into their directory so that millions of files fit in memory.
const BigFile = 1 << 20

// Node is a directory, or a file of at least BigFile bytes.
type Node struct {
	Name       string
	Parent     *Node
	Children   []*Node // largest first
	Size       int64   // bytes allocated on disk
	Files      int64
	SmallSize  int64 // files under BigFile directly in this directory
	SmallCount int64
	Newest     int64           // newest file modification, unix seconds
	Kinds      *[NumCats]int64 // SmallSize by category, where files have their own
	Marks      Mark
	Dir        bool
	Unreadable bool
}

// Mark records small files whose presence says what a folder is.
type Mark uint8

const (
	MarkCacheTag Mark = 1 << iota // CACHEDIR.TAG, https://bford.info/cachedir/
	MarkVenv                      // pyvenv.cfg
)

// Path returns the absolute path. A disk's Name is its full path.
func (n *Node) Path() string {
	if n.Parent == nil || n.Parent.Name == "" {
		return n.Name
	}
	return filepath.Join(n.Parent.Path(), n.Name)
}

// Tops returns the scanned places: the children of a joined result, or the
// node itself.
func (n *Node) Tops() []*Node {
	if n.Name == "" {
		return n.Children
	}
	return []*Node{n}
}

// Child returns the named child, or nil.
func (n *Node) Child(name string) *Node {
	for _, c := range n.Children {
		if SameName(c.Name, name) {
			return c
		}
	}
	return nil
}

// SameName compares file names the way the system does.
func SameName(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// Within reports whether path is dir or something below it.
func Within(path, dir string) bool {
	if SameName(path, dir) {
		return true
	}
	sep := string(filepath.Separator)
	dir = strings.TrimSuffix(dir, sep) + sep
	return len(path) > len(dir) && SameName(path[:len(dir)], dir)
}

// Below returns the parts of path under dir, or false when it is elsewhere.
func Below(path, dir string) ([]string, bool) {
	if !Within(path, dir) {
		return nil, false
	}
	rest := strings.Trim(path[len(dir):], string(filepath.Separator))
	if rest == "" {
		return nil, true
	}
	return strings.Split(rest, string(filepath.Separator)), true
}

// Find returns the node at an absolute path, or nil if the tree has none.
func (n *Node) Find(path string) *Node {
	var best *Node
	for _, t := range n.Tops() {
		if Within(path, t.Name) && (best == nil || len(t.Name) > len(best.Name)) {
			best = t
		}
	}
	if best == nil {
		return nil
	}
	parts, _ := Below(path, best.Name)
	for _, part := range parts {
		if best = best.Child(part); best == nil {
			return nil
		}
	}
	return best
}

// Replace swaps n for a fresh measurement (nil when it no longer exists) and
// corrects every ancestor's totals.
func (n *Node) Replace(fresh *Node) {
	p := n.Parent
	if p == nil { // the scanned folder itself stays, with new content
		name := n.Name
		*n = Node{Dir: true}
		if fresh != nil {
			*n = *fresh
		}
		n.Name = name
		for _, c := range n.Children {
			c.Parent = n
		}
		return
	}
	var size, files int64
	kept := make([]*Node, 0, len(p.Children))
	for _, c := range p.Children {
		if c != n {
			kept = append(kept, c)
		}
	}
	if fresh != nil {
		fresh.Name, fresh.Parent = n.Name, p
		size, files = fresh.Size, fresh.Files
		kept = append(kept, fresh)
	}
	p.Children = kept
	for a := p; a != nil; a = a.Parent {
		a.Size += size - n.Size
		a.Files += files - n.Files
		sortNodes(a.Children)
	}
}

func sortNodes(ns []*Node) {
	sort.Slice(ns, func(i, j int) bool {
		if ns[i].Size != ns[j].Size {
			return ns[i].Size > ns[j].Size
		}
		return ns[i].Name < ns[j].Name
	})
}

// AgeLabels name the buckets of Result.Ages.
var AgeLabels = [...]string{"under 1 month", "1-3 months", "3-6 months", "6-12 months", "1-2 years", "over 2 years"}

var ageDays = [...]int64{30, 90, 180, 365, 730}

// ExtStat is the space used by one file extension.
type ExtStat struct {
	Ext   string
	Size  int64
	Count int64
}

// Result is a finished scan.
type Result struct {
	Root       *Node
	Cats       [NumCats]int64
	Ages       [len(AgeLabels)]int64
	Exts       []ExtStat // largest first
	Unreadable int64
	Elapsed    time.Duration
	Taken      time.Time
	Admin      bool   // scanned as root
	Warning    string // why it was not, although it should have been
}

// Progress can be read while a scan is running.
type Progress struct {
	Files, Bytes atomic.Int64
	Current      atomic.Value // string
}

type inode struct{ dev, ino uint64 }

type scanner struct {
	ctx    context.Context
	prog   *Progress
	devs   map[uint64]bool
	skip   map[string]bool
	sem    chan struct{}
	wg     sync.WaitGroup
	links  sync.Map
	now    int64
	mu     sync.Mutex
	res    *Result
	extMap map[string]*ExtStat
}

// Scan measures root without leaving its volume or following symlinks.
func Scan(ctx context.Context, root string, prog *Progress) (*Result, error) {
	start := time.Now()
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if prog == nil {
		prog = &Progress{}
	}
	s := &scanner{
		ctx: ctx, prog: prog, now: start.Unix(),
		devs:   map[uint64]bool{statOf(root, fi).dev: true},
		skip:   map[string]bool{},
		sem:    make(chan struct{}, runtime.NumCPU()*2),
		res:    &Result{},
		extMap: map[string]*ExtStat{},
	}
	joined(root, s.devs, s.skip)
	n := &Node{Name: root, Dir: fi.IsDir()}
	if fi.IsDir() {
		s.dir(n, root, contextCat(root))
		s.wg.Wait()
	} else {
		st := statOf(root, fi)
		n.Size, n.Files, n.Newest = st.size, 1, fi.ModTime().Unix()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.total(n)
	for _, e := range s.extMap {
		s.res.Exts = append(s.res.Exts, *e)
	}
	sort.Slice(s.res.Exts, func(i, j int) bool { return s.res.Exts[i].Size > s.res.Exts[j].Size })
	s.res.Root, s.res.Elapsed, s.res.Taken = n, time.Since(start), time.Now()
	s.res.Admin = IsAdmin()
	return s.res, nil
}

func (s *scanner) dir(n *Node, path string, cat Category) {
	if s.ctx.Err() != nil {
		return
	}
	s.prog.Current.Store(path)
	f, err := os.Open(path)
	if err != nil {
		n.Unreadable = true
		return
	}
	// Readdir returns what it read before an error, so keep both.
	infos, err := f.Readdir(-1)
	_ = f.Close()
	if err != nil {
		n.Unreadable = true
	}

	var cats [NumCats]int64
	var ages [len(AgeLabels)]int64
	exts := map[string]ExtStat{}
	var bytes, files int64
	var subs []*Node
	var subCats []Category
	for _, fi := range infos {
		st := statOf(filepath.Join(path, fi.Name()), fi)
		if fi.IsDir() {
			child := filepath.Join(path, fi.Name())
			if !s.devs[st.dev] || s.skip[child] {
				continue
			}
			c := &Node{Name: fi.Name(), Parent: n, Dir: true}
			n.Children = append(n.Children, c)
			if st.dataless {
				continue // cloud-only folder: listing it would download it
			}
			subs = append(subs, c)
			subCats = append(subCats, dirCat(child, fi.Name(), cat))
			continue
		}
		if st.links > 1 {
			if _, seen := s.links.LoadOrStore(inode{st.dev, st.ino}, true); seen {
				continue
			}
		}
		switch fi.Name() {
		case "CACHEDIR.TAG":
			n.Marks |= MarkCacheTag
		case "pyvenv.cfg":
			n.Marks |= MarkVenv
		}
		mt := fi.ModTime().Unix()
		files++
		bytes += st.size
		if st.size >= BigFile {
			n.Children = append(n.Children, &Node{Name: fi.Name(), Parent: n, Size: st.size, Files: 1, Newest: mt})
		} else {
			n.SmallSize += st.size
			n.SmallCount++
			if cat == CatOther {
				if n.Kinds == nil {
					n.Kinds = new([NumCats]int64)
				}
				n.Kinds[fileCat(fi.Name(), cat)] += st.size
			}
		}
		if mt > n.Newest && mt <= s.now {
			n.Newest = mt
		}
		cats[fileCat(fi.Name(), cat)] += st.size
		ages[ageBucket(s.now-mt)] += st.size
		ext := extOf(fi.Name())
		e := exts[ext]
		e.Size += st.size
		e.Count++
		exts[ext] = e
	}
	s.prog.Files.Add(files)
	s.prog.Bytes.Add(bytes)
	s.mu.Lock()
	for i, v := range cats {
		s.res.Cats[i] += v
	}
	for i, v := range ages {
		s.res.Ages[i] += v
	}
	for k, v := range exts {
		e := s.extMap[k]
		if e == nil {
			e = &ExtStat{Ext: k}
			s.extMap[k] = e
		}
		e.Size += v.Size
		e.Count += v.Count
	}
	s.mu.Unlock()

	for i, c := range subs {
		p, sc := filepath.Join(path, c.Name), subCats[i]
		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.dir(c, p, sc)
			}()
		default:
			s.dir(c, p, sc)
		}
	}
}

func (s *scanner) total(n *Node) {
	if !n.Dir {
		return
	}
	if n.Unreadable {
		s.res.Unreadable++
	}
	n.Size, n.Files = n.SmallSize, n.SmallCount
	for _, c := range n.Children {
		s.total(c)
		n.Size += c.Size
		n.Files += c.Files
		n.Newest = max(n.Newest, c.Newest)
	}
	sortNodes(n.Children)
}

func ageBucket(seconds int64) int {
	for i, d := range ageDays {
		if seconds < d*86400 {
			return i
		}
	}
	return len(ageDays)
}

// BigFiles returns the largest files, biggest first.
func BigFiles(root *Node, limit int) []*Node {
	var out []*Node
	var walk func(*Node)
	walk = func(n *Node) {
		if !n.Dir {
			out = append(out, n)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	sortNodes(out)
	return out[:min(limit, len(out))]
}
