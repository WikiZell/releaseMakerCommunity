//go:build windows

package instance

import (
	"errors"

	"golang.org/x/sys/windows"
)

func tryLock(dir string) (func(), error) {
	name, err := windows.UTF16PtrFromString(`Local\` + key(dir))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, true, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, ErrRunning
	}
	if err != nil {
		return nil, err
	}
	return func() {
		_ = windows.ReleaseMutex(h)
		_ = windows.CloseHandle(h)
	}, nil
}
