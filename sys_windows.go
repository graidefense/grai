package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	noFollow = 0
	exe      = ".exe"

	createNoWindow  = 0x08000000
	detachedProcess = 0x00000008
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	diskFree     = kernel32.NewProc("GetDiskFreeSpaceExW")
	memoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	drivesMask   = kernel32.NewProc("GetLogicalDrives")
	driveType    = kernel32.NewProc("GetDriveTypeW")
	volumeInfo   = kernel32.NewProc("GetVolumeInformationW")
	errorMode    = kernel32.NewProc("SetErrorMode")
	lockFile     = kernel32.NewProc("LockFileEx")
)

// No dialog when a card reader is empty.
func init() { errorMode.Call(1) }

func detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}
}

func apart(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// child hides the console of a program. Windows doesn't end it with grai, so
// grai stops the engine itself, except when grai is killed the hard way.
func child(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func closeWindow(p *os.Process) {
	c := exec.Command("taskkill", "/PID", strconv.Itoa(p.Pid)) // asks, without /F
	child(c)
	c.Run()
}

func lockAlone(f *os.File) bool {
	var o syscall.Overlapped
	r, _, _ := lockFile.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&o))) // exclusive, and don't wait
	return r != 0
}

func diskSpace(dir string) (free, size int64, ok bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, false
	}
	r, _, _ := diskFree.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&size)), 0)
	return free, size, r != 0
}

func memory() uint64 {
	var m struct {
		length, load                                      uint32
		total, avail, page, pageAvail, virt, virtAvail, x uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	memoryStatus.Call(uintptr(unsafe.Pointer(&m)))
	return m.total
}

// volume returns the label, the serial number and the flags of E:\.
func volume(at string) (label, serial string, readOnly, ok bool) {
	p, err := syscall.UTF16PtrFromString(at)
	if err != nil {
		return
	}
	var name [261]uint16
	var n, longest, flags uint32
	r, _, _ := volumeInfo.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)),
		uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&longest)), uintptr(unsafe.Pointer(&flags)), 0, 0)
	return syscall.UTF16ToString(name[:]), fmt.Sprintf("%04X-%04X", n>>16, n&0xffff), flags&0x80000 != 0, r != 0
}

func volumeOf(dir string, _ os.FileInfo) string {
	if len(dir) < 2 || dir[1] != ':' {
		return ""
	}
	_, serial, _, _ := volume(dir[:2] + `\`)
	return serial
}

// hardware asks the drive behind a letter who made it. That needs no
// administrator, because the device is opened without the right to read it.
func hardware(letter string) (vendor, model string, bus uint32) {
	p, _ := syscall.UTF16PtrFromString(`\\.\` + letter + ":")
	h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	query := [12]byte{} // StorageDeviceProperty, PropertyStandardQuery
	out := make([]byte, 1024)
	var n uint32
	if syscall.DeviceIoControl(h, 0x2D1400, &query[0], uint32(len(query)), &out[0], uint32(len(out)), &n, nil) != nil {
		return
	}
	return parseDescriptor(out[:n])
}

func systemDrives() []Drive {
	mask, _, _ := drivesMask.Call()
	var out []Drive
	for i := range 26 {
		if mask>>i&1 == 0 {
			continue
		}
		letter := string(rune('A' + i))
		at := letter + `:\`
		p, _ := syscall.UTF16PtrFromString(at)
		kind, _, _ := driveType.Call(uintptr(unsafe.Pointer(p)))
		if kind != 2 && kind != 3 { // removable or fixed; not a network or a CD
			continue
		}
		vendor, model, bus := hardware(letter)
		card := bus == 12 || bus == 13
		if kind != 2 && bus != 7 && !card {
			continue
		}
		label, serial, readOnly, ok := volume(at)
		if !ok { // empty, or without a file system
			continue
		}
		d := Drive{Dir: at, Dev: letter + ":", UUID: serial, Label: label, Kind: "USB drive", ReadOnly: readOnly, volume: serial}
		if card {
			d.Kind = "Memory card"
		}
		_, d.Size, _ = diskSpace(at)
		d.identify(vendor, model)
		if d.Label == "" {
			d.Label = d.Kind
		}
		d.ID = hash(d.Dev, at, serial)[:12]
		out = append(out, d)
	}
	nameApart(out)
	return out
}

func editorCommand(editor, file string) *exec.Cmd {
	a := append(strings.Fields(editor), file)
	return exec.Command(a[0], a[1:]...)
}

var editors = []string{"notepad.exe"}
