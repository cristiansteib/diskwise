package scan

import (
	"path/filepath"
	"slices"
	"sort"
)

// Place is a folder or file, with the space that one category uses there.
type Place struct {
	Node *Node
	Size int64
}

// shelves are folders that only collect things. What is on them is listed one
// by one. The folders in dirPaths are shelves too.
var shelves = map[string]bool{".cache": true, "Caches": true, "Logs": true, "Temp": true, ".Trash": true}

// Places lists where a category uses space, largest first. total is all of
// it, including places under 1 MB, which are not listed. Nodes in skip count
// for nothing. home and the folders above it are never shown as one place.
func Places(root *Node, k Category, home string, skip map[*Node]bool) (list []Place, total int64) {
	f := finder{kind: k, home: home, skip: skip}
	for _, top := range root.Tops() {
		f.top = top
		l := f.walk(top, top.Name, contextCat(top.Name))
		f.out = append(f.out, l.places...)
	}
	for _, p := range f.out {
		total += p.Size
		if p.Size >= BigFile {
			list = append(list, p)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Size > list[j].Size })
	return list, total
}

type finder struct {
	kind Category
	home string
	skip map[*Node]bool
	top  *Node
	out  []Place
}

// loose is what lies in folders without a category of their own, where each
// file has its own.
type loose struct {
	places    []Place
	kind, all int64
}

func (l *loose) add(p Place) {
	if p.Size > 0 {
		l.places = append(l.places, p)
		l.kind += p.Size
	}
}

func (f *finder) walk(n *Node, path string, cat Category) (l loose) {
	if f.skip[n] {
		return l
	}
	if !n.Dir {
		l.all = n.Size
		if fileCat(n.Name, cat) == f.kind {
			l.add(Place{n, n.Size})
		}
		return l
	}
	if cat != CatOther && cat == f.kind && n != f.top && !shelves[n.Name] && !isDirPath(path) {
		f.out = append(f.out, Place{n, sumKinds(n, path, cat, f.skip)[f.kind]})
		return l
	}
	l.all = n.SmallSize
	l.add(Place{n, n.small(f.kind, cat)})
	for _, c := range n.Children {
		p, cc := join(path, c.Name), cat
		if c.Dir {
			cc = dirCat(p, c.Name, cat)
		}
		sub := f.walk(c, p, cc)
		l.all += sub.all
		l.kind += sub.kind
		l.places = append(l.places, sub.places...)
	}
	if cat != CatOther {
		f.out = append(f.out, l.places...)
		return loose{}
	}
	// A folder that is mostly of this kind is one place, unless one thing in
	// it says more.
	if len(l.places) > 1 && l.kind*2 >= l.all && n != f.top && !Within(f.home, path) {
		var most int64
		for _, p := range l.places {
			most = max(most, p.Size)
		}
		if most*2 < l.kind {
			l.places = []Place{{n, l.kind}}
		}
	}
	return l
}

// KindsOf splits the size of n by category. Small files of a scan without
// Kinds count as Other.
func KindsOf(n *Node) [NumCats]int64 {
	path := n.Path()
	if !n.Dir {
		return sumKinds(n, path, contextCat(filepath.Dir(path)), nil)
	}
	return sumKinds(n, path, contextCat(path), nil)
}

func sumKinds(n *Node, path string, cat Category, skip map[*Node]bool) (sum [NumCats]int64) {
	var add func(*Node, string, Category)
	add = func(n *Node, path string, cat Category) {
		switch {
		case skip[n]:
			return
		case !n.Dir:
			sum[fileCat(n.Name, cat)] += n.Size
		case cat == CatOther && n.Kinds != nil:
			for k, s := range n.Kinds {
				sum[k] += s
			}
		default:
			sum[cat] += n.SmallSize
		}
		for _, c := range n.Children {
			p := join(path, c.Name)
			if c.Dir {
				add(c, p, dirCat(p, c.Name, cat))
			} else {
				add(c, p, cat)
			}
		}
	}
	add(n, path, cat)
	return sum
}

// small returns how much of a category the files under BigFile use.
func (n *Node) small(k, cat Category) int64 {
	switch {
	case cat != CatOther && cat == k:
		return n.SmallSize
	case cat == CatOther && n.Kinds != nil:
		return n.Kinds[k]
	}
	return 0
}

// HasKinds reports whether the scan sorted small files by category.
func (n *Node) HasKinds() bool {
	return n.Kinds != nil || slices.ContainsFunc(n.Children, (*Node).HasKinds)
}
