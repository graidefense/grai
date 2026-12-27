package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// child ends a program when grai ends, whatever the reason.
func child(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} }

// memory is how much the computer has, in bytes.
func memory() uint64 {
	var si syscall.Sysinfo_t
	syscall.Sysinfo(&si)
	return uint64(si.Totalram) * uint64(si.Unit)
}

// volumeOf names the device a folder lies on, as in /proc/self/mountinfo.
func volumeOf(dir string, st os.FileInfo) string {
	n := uint64(st.Sys().(*syscall.Stat_t).Dev)
	major := n>>8&0xfff | n>>32&^0xfff
	minor := n&0xff | n>>12&^0xff
	return fmt.Sprintf("%d:%d", major, minor)
}

func systemDrives() []Drive { return mountedDrives() }
