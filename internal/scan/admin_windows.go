package scan

import (
	"context"
	"errors"

	"golang.org/x/sys/windows"
)

// IsAdmin reports whether this process runs as administrator.
func IsAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }

// HelperInstalled is false: on Windows, an administrator terminal does the job.
func HelperInstalled() bool { return false }

func adminScan(context.Context, string, *Progress) (*Result, error) {
	return nil, errors.New("not available on Windows")
}
