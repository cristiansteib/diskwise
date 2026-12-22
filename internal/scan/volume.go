package scan

// Volume is a mounted disk.
type Volume struct {
	Name, Path  string
	Total, Free int64
}

// Used counts everything that is not available, snapshots included.
func (v Volume) Used() int64 { return v.Total - v.Free }

// VolumeFor returns the disk that holds path.
func VolumeFor(path string) string {
	best := SystemRoot()
	for _, v := range Volumes() {
		if Within(path, v.Path) && (!Within(path, best) || len(v.Path) > len(best)) {
			best = v.Path
		}
	}
	return best
}
