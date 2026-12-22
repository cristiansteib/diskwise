package scan

import (
	"context"
	"fmt"
	"time"
)

// Best scans with admin rights when they are set up, and as the current user
// otherwise. Result.Warning says why admin rights did not work.
func Best(ctx context.Context, root string, prog *Progress) (*Result, error) {
	if IsAdmin() || !HelperInstalled() {
		return Scan(ctx, root, prog)
	}
	if prog == nil {
		prog = &Progress{}
	}
	res, err := adminScan(ctx, root, prog)
	if err == nil || ctx.Err() != nil {
		return res, err
	}
	prog.Files.Store(0)
	prog.Bytes.Store(0)
	res, err2 := Scan(ctx, root, prog)
	if err2 != nil {
		return nil, err2
	}
	res.Warning = fmt.Sprintf("Scanned without admin rights: %v. Install the admin scanner again (see README).", err)
	return res, nil
}

// Unreadables lists folders that could not be read.
func Unreadables(root *Node) (out []string) {
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Unreadable {
			out = append(out, n.Path())
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

// Age is the time since the scan finished.
func (r *Result) Age() time.Duration { return time.Since(r.Taken) }
