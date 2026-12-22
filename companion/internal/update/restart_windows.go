package update

import (
	"os"
	"os/exec"
	"syscall"
)

// Windows cannot replace a running process: start the new program, then end this one.
func restart(exe string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // new process group
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
