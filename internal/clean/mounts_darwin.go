package clean

import "golang.org/x/sys/unix"

// mountPoints lists every mount.
func mountPoints() (out []string) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	buf := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT); err != nil {
		return nil
	}
	for _, m := range buf[:n] {
		out = append(out, unix.ByteSliceToString(m.Mntonname[:]))
	}
	return out
}
