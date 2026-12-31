package core

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configure(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
func configureEmulator(c *exec.Cmd) {
	// CREATE_NO_WINDOW suppresses the emulator launcher's console only.
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
}
func openFolder(path string) error {
	c := exec.Command("explorer.exe", path)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func tryFileLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
