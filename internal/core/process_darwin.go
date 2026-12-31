package core

import (
	"os"
	"os/exec"
	"syscall"
)

func configure(c *exec.Cmd)        {}
func openFolder(path string) error { return exec.Command("/usr/bin/open", path).Run() }

func configureEmulator(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// The kernel releases the lock even after an unexpected exit.
func tryFileLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
