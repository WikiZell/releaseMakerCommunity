package update

// Restart runs the (new) program in place of this one, with the same arguments. It returns
// only if that fails.
func Restart() error {
	exe, err := installedExe()
	if err != nil {
		return err
	}
	return restart(exe)
}
