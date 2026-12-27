package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"graidefense.com/grai/geist"
)

// root is put in front of /proc, /sys and /run, so tests can simulate drives.
var root = os.Getenv("GRAI_TEST_ROOT")

// Drive describes a place that can hold agents.
type Drive struct {
	ID       string `json:"id"`
	Dir      string `json:"dir"`
	Dev      string `json:"dev,omitempty"` // sdb1; empty for a folder
	UUID     string `json:"-"`
	Label    string `json:"label"` // what the user calls it
	Kind     string `json:"kind"`  // Kaltstahl, FERRIT, USB drive, Folder
	FRAM     bool   `json:"fram"`
	Machdyne bool   `json:"machdyne"`
	Port     string `json:"port,omitempty"` // USB port, tells equal drives apart
	Size     int64  `json:"size"`
	Free     int64  `json:"free"`
	ReadOnly bool   `json:"readonly"`
	Blank    bool   `json:"blank,omitempty"` // there is no file system on it
	Saves    int64  `json:"saves"`           // files written from this computer

	volume string // tells whether the same drive is still in its place
}

// key identifies the drive in this computer's own records.
func (d Drive) key() string {
	switch {
	case d.Dev == "":
		return "folder:" + d.Dir
	case d.UUID != "":
		return d.UUID
	}
	return "unknown"
}

// open gives access for one operation. Nothing stays open in between, because
// that would stop the user from ejecting the drive.
func (d Drive) open() (*geist.Drive, error) {
	st, err := os.Stat(d.Dir)
	if err != nil {
		return nil, errGone
	}
	// If the drive is gone, a leftover folder in its place is not the drive.
	if d.volume != "" && !strings.HasPrefix(d.volume, "0:") && d.volume != volumeOf(d.Dir, st) {
		return nil, errGone
	}
	return geist.Open(d.Dir)
}

var errGone = errors.New("the drive has been unplugged")

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sysRead(elem ...string) string {
	b, _ := os.ReadFile(filepath.Join(append([]string{root}, elem...)...))
	return strings.TrimSpace(string(b))
}

var portRe = regexp.MustCompile(`/(\d+-[\d.]+):\d`)

// describe finds out what kind of drive a block device is.
func describe(dev string) (d Drive, ok bool) {
	d.Dev = dev
	real, err := filepath.EvalSymlinks(filepath.Join(root, "/sys/class/block", dev))
	if err != nil {
		return d, false
	}
	disk := real
	if _, err := os.Stat(filepath.Join(real, "partition")); err == nil {
		disk = filepath.Dir(real)
	}
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return strings.TrimSpace(string(b))
	}
	usb := strings.Contains(real, "/usb")
	card := strings.HasPrefix(dev, "mmcblk")
	if m := portRe.FindAllStringSubmatch(real, -1); m != nil {
		d.Port = m[len(m)-1][1]
	}
	sectors, _ := strconv.ParseInt(read(filepath.Join(disk, "size")), 10, 64)
	d.Size = sectors * 512
	vendor, model := read(filepath.Join(disk, "device/vendor")), read(filepath.Join(disk, "device/model"))
	d.Kind = "USB drive"
	if card {
		d.Kind = "Memory card"
	}
	d.identify(vendor, model)
	for _, l := range strings.Split(sysRead("/run/udev/data/b"+read(filepath.Join(real, "dev"))), "\n") {
		if v, ok := strings.CutPrefix(l, "E:ID_FS_UUID="); ok {
			d.UUID = v
		}
		if v, ok := strings.CutPrefix(l, "E:ID_FS_LABEL="); ok {
			d.Label = v
		}
	}
	return d, usb || card || read(filepath.Join(disk, "removable")) == "1"
}

// identify recognises Machdyne's drives. USB IDs and serial numbers don't tell
// them apart: they are shared or empty. The names and the size do.
func (d *Drive) identify(vendor, model string) {
	if vendor != "Machdyne" {
		return
	}
	d.Machdyne = true
	switch {
	case strings.HasPrefix(model, "FERRIT"):
		d.Kind, d.FRAM = "FERRIT", true
	case strings.HasPrefix(model, "Kaltstahl"), d.Size > 200<<10 && d.Size <= 256<<10: // Windows counts without the file system's own part
		d.Kind, d.FRAM = "Kaltstahl", true
	case model != "":
		d.Kind = model // may hold F-RAM, EEPROM or flash: we can't tell
	}
}

func unescape(s string) string {
	for _, e := range [][2]string{{`\040`, " "}, {`\011`, "\t"}, {`\012`, "\n"}, {`\134`, `\`}} {
		s = strings.ReplaceAll(s, e[0], e[1])
	}
	return s
}

var systemDirs = regexp.MustCompile(`^/($|boot|usr|var|home$|etc|nix|snap)`)

// findDrives lists every plugged-in, mounted drive. Eight at once is normal.
// Tests simulate Linux on any system.
func findDrives() []Drive {
	if root != "" {
		return mountedDrives()
	}
	return systemDrives()
}

func mountedDrives() []Drive {
	f, err := os.Open(filepath.Join(root, "/proc/self/mountinfo"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Drive
	seen := map[string]bool{}
	for sc := bufio.NewScanner(f); sc.Scan(); {
		l, r, ok := strings.Cut(sc.Text(), " - ")
		a, b := strings.Fields(l), strings.Fields(r)
		if !ok || len(a) < 6 || len(b) < 2 || !strings.HasPrefix(b[1], "/dev/") || a[3] != "/" {
			continue
		}
		dir := unescape(a[4])
		if systemDirs.MatchString(dir) {
			continue
		}
		dev := filepath.Base(unescape(b[1]))
		if p, err := filepath.EvalSymlinks(unescape(b[1])); err == nil {
			dev = filepath.Base(p)
		}
		if seen[dev] {
			continue
		}
		// A drive pulled out without ejecting can stay mounted for a while,
		// but its device is gone from /sys and describe says so.
		d, ok := describe(dev)
		if !ok {
			continue
		}
		seen[dev] = true
		d.Dir, d.volume = dir, a[2]
		d.ID = hash(dev, dir, d.UUID)[:12]
		d.ReadOnly = a[5] == "ro" || strings.HasPrefix(a[5], "ro,")
		if len(b) > 2 && strings.HasPrefix(b[2], "ro") {
			d.ReadOnly = true
		}
		if d.Label == "" {
			d.Label = d.Kind
		}
		out = append(out, d)
	}
	nameApart(out)
	return out
}

// nameApart adds the USB port to drives that would otherwise look the same.
func nameApart(ds []Drive) {
	n := map[string]int{}
	for _, d := range ds {
		n[d.Label]++
	}
	for i, d := range ds {
		if n[d.Label] > 1 {
			where := d.Port
			if where == "" {
				where = d.Dev
			} else {
				where = "port " + where
			}
			ds[i].Label += " (" + where + ")"
		}
	}
}

func folderDrive(dir string) Drive {
	d := Drive{ID: hash("folder", dir)[:12], Dir: dir, Label: filepath.Base(dir), Kind: "Folder"}
	if dir == hereDir() {
		d.Label = "This computer"
	}
	return d
}

// hereDir is the computer's own place for agents: ~/.local/share/grai/agents
func hereDir() string { return dataDir() }

func (d *Drive) measure() {
	if free, size, ok := diskSpace(d.Dir); ok {
		d.Free = free
		if d.Dev != "" && size > 0 {
			d.Size = size
		}
	}
}

// mounter mounts Machdyne drives on systems where nothing else does, such as
// a bare window manager or a server. It uses udisks, which needs no root.
type mounter map[string]*struct {
	since time.Time
	tried bool
}

func (m mounter) check(mounted []Drive, now time.Time) (blank []Drive) {
	have := map[string]bool{}
	for _, d := range mounted {
		have[d.Dev] = true
	}
	ents, _ := os.ReadDir(filepath.Join(root, "/sys/class/block"))
	present := map[string]bool{}
	for _, e := range ents {
		dev := e.Name()
		if !strings.HasPrefix(dev, "sd") {
			continue
		}
		d, _ := describe(dev)
		if !d.Machdyne || d.Size == 0 {
			continue
		}
		present[dev] = true
		s := m[dev]
		if s == nil {
			s = &struct {
				since time.Time
				tried bool
			}{since: now}
			m[dev] = s
		}
		if have[dev] {
			s.tried = true // ejected by the user later: don't mount it again
			continue
		}
		if !s.tried && now.Sub(s.since) > 4*time.Second {
			s.tried = true
			if root == "" {
				go exec.Command("udisksctl", "mount", "--no-user-interaction", "-b", "/dev/"+dev).Run()
			}
		}
		if s.tried && d.UUID == "" && !partitioned(ents, dev) && strings.TrimLeft(dev[2:], "abcdefghijklmnopqrstuvwxyz") == "" {
			d.ID, d.Blank, d.Label = hash("blank", dev)[:12], true, d.Kind
			blank = append(blank, d)
		}
	}
	for dev := range m {
		if !present[dev] {
			delete(m, dev)
		}
	}
	nameApart(blank)
	return blank
}

func partitioned(ents []os.DirEntry, disk string) bool {
	for _, e := range ents {
		if e.Name() != disk && strings.HasPrefix(e.Name(), disk) {
			return true
		}
	}
	return false
}
