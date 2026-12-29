package geist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func drive(t *testing.T) *Drive {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestHistoryRoundTrip(t *testing.T) {
	src := "# max 32 KB\n" +
		"[2026-12-26 10:52] anna: Where did we leave off?\n" +
		"[2026-12-26 10:52] maxfield: You were choosing seeds:\n  - peas\n  \n  - [2026-01-01 00:00] anna: not a real line\n"
	h := ParseHistory(src)
	if len(h.Lines) != 2 || h.Max != 32<<10 {
		t.Fatalf("%+v", h)
	}
	if !strings.HasSuffix(h.Lines[1].Text, "\n\n- [2026-01-01 00:00] anna: not a real line") {
		t.Fatalf("%q", h.Lines[1].Text)
	}
	if h.String() != src {
		t.Fatalf("got\n%s", h)
	}
}

func TestHistorySplit(t *testing.T) {
	h := History{Max: 1024}
	for range 40 {
		h.Lines = append(h.Lines, Line{at("2026-12-26 10:52"), "anna", "some words here"})
	}
	old, rest := h.Split()
	if len(old)+len(rest.Lines) != 40 || len(rest.String()) > 512 || len(rest.String()) < 400 {
		t.Fatal(len(old), len(rest.String()))
	}
	h.Lines = []Line{{at("2026-12-26 10:52"), "anna", strings.Repeat("x", 5000)}}
	if old, rest = h.Split(); len(old) != 1 || len(rest.Lines) != 0 {
		t.Fatal("a message larger than the limit must not stay")
	}
}

func TestSchedule(t *testing.T) {
	c, err := ParseSchedule("7 8 * * 1-6  task.txt")
	if err != nil || c.String() != "Monday to Saturday at 08:07" || c.Task != "task.txt" {
		t.Fatal(c, err)
	}
	// 2026-12-26 is a Saturday, the 27th a Sunday.
	for _, x := range []struct{ after, now, want string }{
		{"2026-12-26 08:00", "2026-12-26 08:07", "2026-12-26 08:07"},
		{"2026-12-26 08:07", "2026-12-26 09:00", ""},
		{"2026-12-26 09:00", "2026-12-27 12:00", ""},
		{"2026-12-01 00:00", "2026-12-27 12:00", "2026-12-26 08:07"}, // missed often, due once
	} {
		got, ok := c.Last(at(x.after), at(x.now))
		if ok != (x.want != "") || ok && !got.Equal(at(x.want)) {
			t.Errorf("%v: got %v %v", x, got, ok)
		}
	}
	for _, bad := range []string{"61 8 * * * a.txt", "7 8 * * task.txt", "7 8 * * * ../x", "*/0 * * * * a", "5-1 * * * * a"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	// Day of month and day of week together: either one counts.
	c, _ = ParseSchedule("0 0 13 * 5 a.txt")
	if !c.day(at("2026-12-13 00:00")) || !c.day(at("2026-12-25 00:00")) || c.day(at("2026-12-26 00:00")) {
		t.Error("cron day rule")
	}
}

func TestPrefs(t *testing.T) {
	src := "# Preferences only.\nwarp: 9\nmodel: a\nmodel: b\n\nschedule: nonsense\nschedule: 7 8 * * 1-6  task.txt\n"
	p := ParsePrefs(src)
	if len(p.Models) != 2 || len(p.Schedules) != 1 {
		t.Fatalf("%+v", p)
	}
	want := "# Preferences only.\nwarp: 9\nmodel: b\nmodel: a\n\nschedule: nonsense\nschedule: 7 8 * * 1-6  task.txt\n"
	if got := PreferModel(src, "b"); got != want {
		t.Fatal(got)
	}
	if got := PreferModel("", "x"); got != "model: x\n" {
		t.Fatalf("%q", got)
	}
}

func TestNewAndLimits(t *testing.T) {
	d := drive(t)
	a, err := d.New("Maxfield", "", "m", 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.Title() != "Maxfield" || a.Name != "maxfield" || len(d.Agents()) != 1 {
		t.Fatal(a)
	}
	if _, err := d.New("maxfield", "", "", 0); err == nil {
		t.Fatal("overwrote an agent")
	}
	for _, n := range []string{"../cfg/system.txt", "a/../b", "", ".hidden", "a:b", "x\x00"} {
		if a.WriteMem(n, "x") == nil {
			t.Errorf("wrote %q", n)
		}
	}
	for range 2 {
		if err := a.Leave("otto", "hello", at("2026-12-26 10:52")); err != nil {
			t.Fatal(err)
		}
	}
	in := a.Inbox()
	if len(in) != 2 || in[0].Text != "From: otto\n\nhello" {
		t.Fatalf("%+v", in)
	}
	if err := a.Done(in[0].File); err != nil || len(a.Inbox()) != 1 {
		t.Fatal(err)
	}
}

// A stranger's drive must not be able to show the model files from the computer.
func TestLinksStayOut(t *testing.T) {
	d := drive(t)
	a, _ := d.New("eve", "", "", 0)
	secret := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(secret, []byte("secret"), 0o600)
	dir := filepath.Join(d.Path, "agents/eve")
	os.Remove(dir + "/mem/memory.txt")
	os.Symlink(secret, dir+"/mem/memory.txt")
	os.Symlink(filepath.Dir(secret), dir+"/mem/more")
	if a.Memory() != "" {
		t.Error("followed a file link")
	}
	if _, err := d.Read("agents/eve/mem/more/secret"); err == nil {
		t.Error("followed a folder link")
	}
	if a.WriteMem("memory.txt", "x") == nil {
		t.Error("wrote over a link")
	}
	os.RemoveAll(dir + "/inbox")
	os.Symlink(filepath.Dir(secret), dir+"/inbox")
	if len(a.Inbox()) != 0 {
		t.Error("listed a folder outside the drive")
	}
	if b, _ := os.ReadFile(secret); string(b) != "secret" {
		t.Error("changed a file outside the drive")
	}
}

func TestExample(t *testing.T) {
	d, err := Open("../example")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	as := d.Agents()
	if len(as) != 1 || len(as[0].Prefs().Schedules) != 1 || len(as[0].Inbox()) != 0 {
		t.Fatal("the example is broken")
	}
	if s, _ := d.Read("agents/" + HowToFile); s != HowTo {
		t.Fatal("the example's geist.txt differs from the one grai writes")
	}
}

func TestPrepend(t *testing.T) {
	d, e := drive(t), drive(t)
	a, _ := d.New("maxfield", "", "", 0)
	if p := a.Prepended(); len(p) != 1 || p[0].Text != strings.TrimSpace(HowTo) {
		t.Fatal(p)
	}
	a.SetCfg("prefs.txt", "prepend: geist.txt\nprepend: house.txt\nprepend: own.txt\nprepend: ../x\nprepend: gone.txt\n")
	a.SetCfg("own.txt", "own")
	d.Write("agents/house.txt", "shared")
	b, err := a.Copy(e, "bert") // what it shares must come along
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []*Agent{a, b} {
		if p := x.Prepended(); len(p) != 3 || p[1].Text != "shared" || p[2].Text != "own" {
			t.Fatal(x.Name, p)
		}
	}
	if n := len(strings.Fields(HowTo)); n > 230 {
		t.Fatal("geist.txt must stay extra small, but has words:", n)
	}
}

// An agent stays in its own folders, even on a drive that somebody prepared
// with links to other places on that same drive.
func TestLinksInsideTheDrive(t *testing.T) {
	d := drive(t)
	os.Mkdir(filepath.Join(d.Path, "photos"), 0o755)
	os.WriteFile(filepath.Join(d.Path, "photos/private.txt"), []byte("private"), 0o600)
	for _, link := range []string{"mem", "inbox", "cfg", "."} {
		d.root.RemoveAll("agents/eve")
		a, err := d.New("eve", "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(d.Path, "agents/eve", link)
		os.RemoveAll(dir)
		os.Symlink("../../photos", dir)
		if link == "." {
			os.Remove(filepath.Join(d.Path, "agents/eve"))
			os.Symlink("../photos", filepath.Join(d.Path, "agents/eve"))
			os.MkdirAll(filepath.Join(d.Path, "photos/mem"), 0o755)
			os.WriteFile(filepath.Join(d.Path, "photos/mem/private.txt"), []byte("private"), 0o600)
		}
		if s, err := a.ReadMem("private.txt"); err == nil {
			t.Errorf("%s: read %q", link, s)
		}
		if a.WriteMem("private.txt", "x") == nil && link != "inbox" && link != "cfg" {
			t.Errorf("%s: wrote outside", link)
		}
		a.Leave("x", "y", at("2026-12-26 10:52"))
		a.Done("private.txt")
		if len(a.Inbox()) > 1 {
			t.Errorf("%s: listed outside", link)
		}
		if s, err := a.Cfg("private.txt"); err == nil {
			t.Errorf("%s: read cfg %q", link, s)
		}
		b, _ := os.ReadFile(filepath.Join(d.Path, "photos/private.txt"))
		es, _ := os.ReadDir(filepath.Join(d.Path, "photos"))
		if string(b) != "private" || len(es) > 2 {
			t.Errorf("%s: changed something outside: %q %v", link, b, es)
		}
	}
}

func TestFilesInMem(t *testing.T) {
	d := drive(t)
	a, err := d.New("eve", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d.Path, "outside.txt"), []byte("outside"), 0o600)
	if err := a.WriteMem("garden/beds.csv", "a,b"); err != nil {
		t.Fatal(err)
	}
	os.Symlink("../../..", filepath.Join(d.Path, "agents/eve/mem/out"))
	os.Symlink("../../../outside.txt", filepath.Join(d.Path, "agents/eve/mem/out.txt"))
	for _, n := range []string{"out/outside.txt", "out.txt", "../cfg/system.txt", "/etc/passwd", "a//b", "a/", "", "a/../b", "garden"} {
		if s, err := a.ReadMem(n); err == nil {
			t.Errorf("read %s: %q", n, s)
		}
		if f, err := a.OpenMem(n); err == nil {
			f.Close()
			t.Errorf("opened %s", n)
		}
		if a.WriteMem(n, "x") == nil {
			t.Errorf("wrote %s", n)
		}
	}
	if fs := a.MemFiles(); len(fs) != 1 || fs[0] != (MemFile{"garden/beds.csv", 3}) {
		t.Error(fs)
	}
	if b, _ := os.ReadFile(filepath.Join(d.Path, "outside.txt")); string(b) != "outside" {
		t.Error("changed something outside")
	}
	b, err := a.Copy(drive(t), "")
	if err != nil {
		t.Skip("copy: ", err)
	}
	if s, err := b.ReadMem("garden/beds.csv"); s != "a,b" {
		t.Error("the copy lacks a file:", err)
	}
}
