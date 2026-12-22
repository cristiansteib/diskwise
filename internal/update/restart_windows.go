package update

import (
	"errors"
	"os"
	"os/exec"
)

// Restart runs the new program and ends with its exit code.
func (u *Updater) Restart() error {
	cmd := exec.Command(u.Exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), skipEnv+"=1")
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return err
	}
	os.Exit(cmd.ProcessState.ExitCode())
	return nil
}
