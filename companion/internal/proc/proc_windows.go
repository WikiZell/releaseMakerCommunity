// Package proc holds process helpers shared by the tools the companion runs.
package proc

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// Hide keeps console programs (MediaInfo, ffmpeg) from flashing a window when the
// companion runs from the tray.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
