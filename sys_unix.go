//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"
)

const noFollow = syscall.O_NOFOLLOW

// detach lets a program live on when the terminal it came from is closed.
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// apart keeps Ctrl+C in the terminal from reaching a program.
func apart(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// closeWindow asks a browser to close properly.
func closeWindow(p *os.Process) { p.Signal(syscall.SIGTERM) }

// lockAlone makes sure that there is one background process.
func lockAlone(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// diskSpace returns what is free for this user, and the size, in bytes.
func diskSpace(dir string) (free, size int64, ok bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize), true
}

const exe = ""

func editorCommand(editor, file string) *exec.Cmd {
	return exec.Command("sh", "-c", editor+` "$1"`, "sh", file) // EDITOR may hold options
}

var editors = []string{"nano", "vi"}
