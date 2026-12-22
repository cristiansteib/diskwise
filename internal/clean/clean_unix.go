//go:build unix

package clean

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

// CurrentUser finds the real user behind sudo, so that "~" is their home.
func CurrentUser() (User, error) {
	if name := os.Getenv("SUDO_USER"); os.Geteuid() == 0 && name != "" && name != "root" {
		u, err := user.Lookup(name)
		if err != nil {
			return User{}, err
		}
		uid, err1 := strconv.Atoi(u.Uid)
		gid, err2 := strconv.Atoi(u.Gid)
		return User{u.HomeDir, name, uid, gid, true}, errors.Join(err1, err2)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return User{}, err
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	return User{Home: home, Name: os.Getenv("USER"), UID: os.Geteuid(), GID: os.Getegid()}, nil
}

// lower makes a command started by root run as the real user.
func (u User) lower(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(u.UID), Gid: uint32(u.GID)}}
}

func systemSealed() []string {
	return []string{"/System", "/usr", "/bin", "/sbin", "/etc", "/private/etc", "/private/var/db", "/Library/Apple",
		"/Library/Keychains", "/boot", "/dev", "/proc", "/sys", "/lib", "/lib64", "/var/lib/dpkg", "/var/lib/rpm"}
}

func systemKeep() []string {
	return []string{"/Applications", "/Library/Caches", "/Library/Developer", "/Library/Application Support",
		"/private/var/log", "/private/var/folders", "/private/var/vm", "/private/tmp", "/usr/local", "/opt/homebrew",
		"/var/log", "/var/cache", "/var/lib", "/var/tmp", "/tmp", "/home", "/root", "/Volumes", "/mnt", "/media", "/srv"}
}

func isMount(path, parent string) bool {
	if filepath.Dir(path) == "/Volumes" {
		return true
	}
	a, err1 := os.Lstat(path)
	b, err2 := os.Lstat(parent)
	if err1 != nil || err2 != nil {
		return true
	}
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return !ok1 || !ok2 || sa.Dev != sb.Dev
}

func (u User) trash(path string) error {
	if runtime.GOOS == "darwin" {
		// The system tool records the origin, so "Put Back" works.
		if _, err := os.Stat("/usr/bin/trash"); err == nil {
			return u.Run([]string{"/usr/bin/trash", path})
		}
		_, err := moveInto(filepath.Join(u.Home, ".Trash"), path)
		return err
	}
	base := filepath.Join(u.Home, ".local/share/Trash")
	for _, d := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o700); err != nil {
			return err
		}
	}
	dest, err := moveInto(filepath.Join(base, "files"), path)
	if err != nil {
		return err
	}
	info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n", (&url.URL{Path: path}).EscapedPath(), time.Now().Format("2006-01-02T15:04:05"))
	return os.WriteFile(filepath.Join(base, "info", filepath.Base(dest)+".trashinfo"), []byte(info), 0o600)
}

func moveInto(dir, path string) (string, error) {
	dest := filepath.Join(dir, filepath.Base(path))
	if _, err := os.Lstat(dest); err == nil {
		dest += time.Now().Format(" 2006-01-02 150405.000000")
	}
	err := os.Rename(path, dest)
	if errors.Is(err, syscall.EXDEV) {
		return "", fmt.Errorf("%s is on another disk than the trash; delete it by hand", path)
	}
	return dest, err
}

// OpenCommand shows path in the file manager.
func (u User) OpenCommand(path string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return u.Command(context.Background(), "open", "-R", path)
	}
	return u.Command(context.Background(), "xdg-open", filepath.Dir(path))
}
