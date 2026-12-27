package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// child: macOS has no way to end a program together with its parent. grai
// stops the engine itself, except when grai is killed the hard way.
func child(c *exec.Cmd) {}

func memory() uint64 {
	b, _ := exec.Command("/usr/sbin/sysctl", "-n", "hw.memsize").Output()
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func volumeOf(dir string, st os.FileInfo) string {
	return fmt.Sprint("dev", st.Sys().(*syscall.Stat_t).Dev)
}

var knownVolumes = map[string]*Drive{} // what diskutil said, because it is slow to ask

// systemDrives looks at /Volumes, where macOS mounts every drive.
func systemDrives() []Drive {
	var out []Drive
	main, _ := os.Stat("/")
	seen := map[string]bool{}
	ents, _ := os.ReadDir("/Volumes")
	for _, e := range ents {
		dir := filepath.Join("/Volumes", e.Name())
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || main != nil && volumeOf(dir, st) == volumeOf("/", main) {
			continue // the system's own disk, or an empty folder
		}
		key := dir + " " + volumeOf(dir, st)
		seen[key] = true
		if _, ok := knownVolumes[key]; !ok {
			b, _ := exec.Command("/usr/sbin/diskutil", "info", "-plist", dir).Output()
			d := parseDiskutil(string(b), dir)
			if d != nil {
				d.volume = volumeOf(dir, st)
			}
			knownVolumes[key] = d
		}
		if d := knownVolumes[key]; d != nil {
			out = append(out, *d)
		}
	}
	for k := range knownVolumes {
		if !seen[k] {
			delete(knownVolumes, k)
		}
	}
	nameApart(out)
	return out
}
