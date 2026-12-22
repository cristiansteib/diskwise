package clean

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"diskwise/internal/scan"
)

// CurrentUser returns the person using the tool.
func CurrentUser() (User, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return User{}, err
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	return User{Home: home, Name: os.Getenv("USERNAME"), UID: -1, GID: -1}, nil
}

func (u User) lower(*exec.Cmd) {}

func systemSealed() []string {
	r := scan.SystemRoot()
	return []string{r + "Windows", r + "Program Files", r + "Program Files (x86)", r + "Recovery", r + "System Volume Information",
		r + "$Recycle.Bin", r + "ProgramData"}
}

func systemKeep() []string { return []string{scan.SystemRoot() + "Users"} }

// mountIn refuses links to other disks. Links below path are safe: deleting
// removes the link, not what it points to.
func mountIn(path string) string {
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeIrregular != 0 {
		return path
	}
	return ""
}

// shFileOpStruct is SHFILEOPSTRUCTW with the layout of 64-bit Windows.
type shFileOpStruct struct {
	hwnd                 uintptr
	wFunc                uint32
	from, to             *uint16
	flags                uint16
	anyOperationsAborted int32
	nameMappings         uintptr
	progressTitle        *uint16
}

const (
	foDelete           = 3
	fofSilent          = 0x4
	fofNoConfirmation  = 0x10
	fofAllowUndo       = 0x40
	fofNoErrorUI       = 0x400
	fofWantNukeWarning = 0x4000 // ask when the recycle bin cannot take it
)

var shFileOperation = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

func (u User) trash(path string) error {
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // the list of paths ends with an empty one
	op := shFileOpStruct{wFunc: foDelete, from: &from[0],
		flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning}
	code, _, _ := shFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if code != 0 || op.anyOperationsAborted != 0 {
		return fmt.Errorf("%s could not be moved to the recycle bin (code %#x); it may be in use", path, code)
	}
	return nil
}

// OpenCommand shows path in the file manager.
func (u User) OpenCommand(path string) *exec.Cmd {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd
}
