//go:build unix

package update

import (
	"os"
	"syscall"
)

// Restart runs the new program in place of this one.
func (u *Updater) Restart() error {
	return syscall.Exec(u.Exe, os.Args, append(os.Environ(), skipEnv+"=1"))
}
