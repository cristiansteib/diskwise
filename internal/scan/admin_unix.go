//go:build unix

package scan

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// IsAdmin reports whether this process runs as root.
func IsAdmin() bool { return os.Geteuid() == 0 }

// HelperPath is where install.sh puts the root-owned scanner.
func HelperPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/PrivilegedHelperTools/diskwise-scan"
	}
	return "/usr/local/libexec/diskwise-scan"
}

// HelperInstalled reports whether admin scans are set up.
func HelperInstalled() bool {
	_, err := os.Stat(HelperPath())
	return err == nil
}

func adminScan(ctx context.Context, root string, prog *Progress) (*Result, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "--", HelperPath(), root)
	// Without a terminal of its own, sudo cannot disturb the interface.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Cancel = stdin.Close // see the helper: this is how it stops
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	last := make(chan string, 1)
	go func() {
		msg := ""
		for sc := bufio.NewScanner(stderr); sc.Scan(); {
			var files, bytes int64
			var cur string
			if n, _ := fmt.Sscanf(sc.Text(), "progress %d %d %q", &files, &bytes, &cur); n == 3 {
				prog.Files.Store(files)
				prog.Bytes.Store(bytes)
				prog.Current.Store(cur)
			} else if !strings.HasPrefix(sc.Text(), "progress ") {
				msg = sc.Text()
			}
		}
		last <- msg
	}()
	res, readErr := Read(stdout)
	if readErr != nil {
		_ = stdin.Close() // stop a helper that still writes
		_ = stdout.Close()
	}
	msg := <-last
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch {
	case errors.Is(readErr, ErrFormat):
		return nil, readErr
	case waitErr != nil && msg != "":
		return nil, errors.New(msg)
	case waitErr != nil:
		return nil, waitErr
	}
	return res, readErr
}
