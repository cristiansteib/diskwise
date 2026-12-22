package scan

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Disks scans several places at once and joins them into one tree. progs has
// one entry for each root.
func Disks(ctx context.Context, roots []string, progs []*Progress) (*Result, error) {
	results, errs := make([]*Result, len(roots)), make([]error, len(roots))
	var wg sync.WaitGroup
	for i, r := range roots {
		wg.Go(func() { results[i], errs[i] = Best(ctx, r, progs[i]) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return Join(results), nil
}

// Join puts the results under one unnamed root. A single result is returned
// as it is.
func Join(results []*Result) *Result {
	if len(results) == 1 {
		return results[0]
	}
	out := &Result{Root: &Node{Dir: true}, Admin: true, Taken: results[0].Taken}
	exts := map[string]ExtStat{}
	for _, r := range results {
		r.Root.Parent = out.Root
		out.Root.Children = append(out.Root.Children, r.Root)
		out.Root.Size += r.Root.Size
		out.Root.Files += r.Root.Files
		out.Root.Newest = max(out.Root.Newest, r.Root.Newest)
		for i, v := range r.Cats {
			out.Cats[i] += v
		}
		for i, v := range r.Ages {
			out.Ages[i] += v
		}
		for _, x := range r.Exts {
			e := exts[x.Ext]
			exts[x.Ext] = ExtStat{x.Ext, e.Size + x.Size, e.Count + x.Count}
		}
		out.Unreadable += r.Unreadable
		out.Elapsed = max(out.Elapsed, r.Elapsed)
		out.Admin = out.Admin && r.Admin
		if r.Taken.Before(out.Taken) {
			out.Taken = r.Taken
		}
		if r.Warning != "" {
			out.Warning = r.Warning
		}
	}
	for _, x := range exts {
		out.Exts = append(out.Exts, x)
	}
	sort.Slice(out.Exts, func(i, j int) bool { return out.Exts[i].Size > out.Exts[j].Size })
	sortNodes(out.Root.Children)
	return out
}

// Capacity adds up the volumes that hold the given places.
func Capacity(roots []string) Volume {
	if len(roots) == 1 {
		return VolumeOf(roots[0])
	}
	var sum Volume
	var names []string
	for _, r := range roots {
		v := VolumeOf(r)
		sum.Total += v.Total
		sum.Free += v.Free
		names = append(names, v.Name)
	}
	sum.Name = strings.Join(names, " + ")
	return sum
}
