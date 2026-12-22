//go:build windows

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getConsoleProcessList = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// openedFromExplorer reports whether this console program was double-clicked: then the
// console window belongs to it alone (from a terminal, the shell shares it).
func openedFromExplorer() bool {
	ids := make([]uint32, 4)
	n, _, _ := getConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}

// startTray opens the tray program next to this one, in its own window-less process.
func startTray() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	tray := filepath.Join(filepath.Dir(exe), "rmc-companion-tray.exe")
	if _, err := os.Stat(tray); err != nil {
		return err
	}
	cmd := exec.Command(tray)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	return cmd.Start()
}
