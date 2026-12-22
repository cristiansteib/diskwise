package scan

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// format changes whenever the layout below, or the categories, change.
const format = "diskwise-scan 3\n"

// oldFormat has no Node.Kinds. An admin scanner that was not updated sends it.
const oldFormat = "diskwise-scan 2\n"

// ErrFormat means that another version of diskwise wrote the data.
var ErrFormat = errors.New("written by another version of diskwise")

type encoder struct {
	w   *bufio.Writer
	buf [binary.MaxVarintLen64]byte
	err error
}

func (e *encoder) int(vs ...int64) {
	for _, v := range vs {
		if _, err := e.w.Write(e.buf[:binary.PutVarint(e.buf[:], v)]); err != nil && e.err == nil {
			e.err = err
		}
	}
}

func (e *encoder) str(s string) {
	e.int(int64(len(s)))
	if _, err := e.w.WriteString(s); err != nil && e.err == nil {
		e.err = err
	}
}

func (e *encoder) node(n *Node) {
	var flags int64
	if n.Dir {
		flags |= 1
	}
	if n.Unreadable {
		flags |= 2
	}
	if n.Kinds != nil {
		flags |= 4
	}
	e.str(n.Name)
	e.int(flags, int64(n.Marks), n.Size, n.Files, n.SmallSize, n.SmallCount, n.Newest, int64(len(n.Children)))
	if n.Kinds != nil {
		e.int(n.Kinds[:]...)
	}
	for _, c := range n.Children {
		e.node(c)
	}
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// Write stores a result so that Read can load it.
func Write(w io.Writer, r *Result) error {
	return errors.Join(WriteHead(w), WriteBody(w, r))
}

// WriteHead is the first part of Write. The admin scanner sends it before it
// scans, so that a version that does not fit is noticed at once.
func WriteHead(w io.Writer) error {
	_, err := io.WriteString(w, format)
	return err
}

// WriteBody is the second part of Write.
func WriteBody(w io.Writer, r *Result) error {
	e := &encoder{w: bufio.NewWriterSize(w, 1<<16)}
	e.int(r.Unreadable, int64(r.Elapsed), r.Taken.Unix(), b2i(r.Admin))
	e.int(r.Cats[:]...)
	e.int(r.Ages[:]...)
	e.int(int64(len(r.Exts)))
	for _, x := range r.Exts {
		e.str(x.Ext)
		e.int(x.Size, x.Count)
	}
	e.node(r.Root)
	return errors.Join(e.err, e.w.Flush())
}

type decoder struct {
	r   *bufio.Reader
	err error
}

func (d *decoder) int() int64 {
	if d.err != nil {
		return 0
	}
	v, err := binary.ReadVarint(d.r)
	d.err = err
	return v
}

func (d *decoder) str() string {
	n := d.int()
	if d.err == nil && (n < 0 || n > 1<<16) {
		d.err = fmt.Errorf("bad text length %d", n)
	}
	if d.err != nil {
		return ""
	}
	b := make([]byte, n)
	_, d.err = io.ReadFull(d.r, b)
	return string(b)
}

func (d *decoder) node(parent *Node) *Node {
	n := &Node{Name: d.str(), Parent: parent}
	flags := d.int()
	n.Dir, n.Unreadable = flags&1 != 0, flags&2 != 0
	n.Marks = Mark(d.int())
	n.Size, n.Files, n.SmallSize, n.SmallCount, n.Newest = d.int(), d.int(), d.int(), d.int(), d.int()
	children := d.int()
	if flags&4 != 0 {
		n.Kinds = new([NumCats]int64)
		for i := range n.Kinds {
			n.Kinds[i] = d.int()
		}
	}
	for i := children; i > 0 && d.err == nil; i-- {
		n.Children = append(n.Children, d.node(n))
	}
	return n
}

// Read loads what Write stored.
func Read(r io.Reader) (*Result, error) {
	d := &decoder{r: bufio.NewReaderSize(r, 1<<20)}
	head := make([]byte, len(format))
	if _, err := io.ReadFull(d.r, head); err != nil {
		return nil, err
	}
	if string(head) != format && string(head) != oldFormat {
		return nil, ErrFormat
	}
	res := &Result{Unreadable: d.int(), Elapsed: time.Duration(d.int()), Taken: time.Unix(d.int(), 0), Admin: d.int() == 1}
	for i := range res.Cats {
		res.Cats[i] = d.int()
	}
	for i := range res.Ages {
		res.Ages[i] = d.int()
	}
	for i := d.int(); i > 0 && d.err == nil; i-- {
		res.Exts = append(res.Exts, ExtStat{d.str(), d.int(), d.int()})
	}
	res.Root = d.node(nil)
	if d.err != nil {
		return nil, fmt.Errorf("incomplete scan data: %w", d.err)
	}
	return res, nil
}
