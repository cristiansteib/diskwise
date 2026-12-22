// Package clean removes things, behind path checks that do not depend on the
// caller having chosen well.
package clean

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"diskwise/internal/scan"
)

// User is the person using the tool, also when it runs through sudo.
type User struct {
	Home     string
	Name     string
	UID, GID int
	Sudo     bool // running as root on behalf of UID
}

// Command prepares a command that runs as the real user, never as root on
// their behalf: brew refuses root, and others would leave root-owned files.
func (u User) Command(ctx context.Context, args ...string) *exec.Cmd {
	name := args[0]
	if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
		name = p
	} else {
		for _, d := range []string{u.Home + "/.local/bin", "/opt/homebrew/bin", "/usr/local/bin", u.Home + "/.local/share/mise/shims", u.Home + "/go/bin"} {
			if fi, err := os.Stat(filepath.Join(d, args[0])); err == nil && !fi.IsDir() {
				name = filepath.Join(d, args[0])
				break
			}
		}
	}
	cmd := exec.CommandContext(ctx, name, args[1:]...)
	cmd.Dir = u.Home
	cmd.WaitDelay = 2 * time.Second
	if u.Sudo {
		cmd.Env = append(os.Environ(), "HOME="+u.Home, "USER="+u.Name, "LOGNAME="+u.Name)
		u.lower(cmd)
	}
	return cmd
}

// Run executes a cleanup command, with extra variables such as "A=b". On
// failure it returns the last output.
func (u User) Run(args []string, env ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := u.Command(ctx, args...)
	if env != nil {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, env...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
		return fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, lines[len(lines)-1])
	}
	return nil
}

func within(path, dir string) bool {
	return scan.Within(strings.ToLower(path), strings.ToLower(dir))
}

// Check refuses paths whose loss breaks the system or the account.
func (u User) Check(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%q is not a clean absolute path", path)
	}
	parent := filepath.Dir(path)
	if parent == path || parent == scan.SystemRoot() {
		return fmt.Errorf("%s is a top-level folder and must stay", path)
	}
	in := func(dirs ...string) (out []string) {
		for _, d := range dirs {
			out = append(out, filepath.Join(u.Home, filepath.FromSlash(d)))
		}
		return out
	}
	// Nothing in these folders may go.
	sealed := append(systemSealed(), in(".ssh", ".gnupg", "Library/Keychains")...)
	for _, s := range sealed {
		if within(path, s) && (!within(path, "/usr/local") || path == "/usr/local") {
			return fmt.Errorf("%s is protected", s)
		}
	}
	// These folders must stay, though things inside them may go.
	keep := append(systemKeep(), sealed...)
	keep = append(keep, u.Home)
	keep = append(keep, in(".config", ".cache", ".local/share", ".local/bin", "Library/Application Support", "Library/Containers",
		"Library/Group Containers", "Library/Preferences", "Library/Caches", "Library/Mail", "Library/Mobile Documents",
		"AppData/Local", "AppData/Roaming", "AppData/LocalLow", "OneDrive",
		"Desktop", "Documents", "Downloads", "Pictures", "Movies", "Videos", "Music", "Library", ".Trash")...)
	for _, k := range keep {
		if within(k, path) {
			return fmt.Errorf("%s is protected because %s must stay", path, k)
		}
	}
	if real, err := filepath.EvalSymlinks(parent); err != nil {
		return err
	} else if !scan.SameName(real, parent) {
		return fmt.Errorf("%s goes through a symlink", parent)
	}
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	if m := mountIn(path); m != "" {
		return fmt.Errorf("a disk is mounted at %s", m)
	}
	return nil
}

// Delete permanently removes path.
func (u User) Delete(path string) error {
	if err := u.Check(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// Empty permanently removes what is inside a folder and keeps the folder.
func (u User) Empty(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	entries, err := os.ReadDir(dir)
	errs := []error{err}
	for _, e := range entries {
		errs = append(errs, u.Delete(filepath.Join(dir, e.Name())))
	}
	return Summary(errs)
}

// Summary joins errors, but shows only the first of many.
func Summary(errs []error) error {
	var real []error
	for _, e := range errs {
		if e != nil {
			real = append(real, e)
		}
	}
	if len(real) > 1 {
		return fmt.Errorf("%w (and %d more)", real[0], len(real)-1)
	}
	return errors.Join(real...)
}

// Trash moves path to the user's trash, where it can be restored.
func (u User) Trash(path string) error {
	if err := u.Check(path); err != nil {
		return err
	}
	return u.trash(path)
}
