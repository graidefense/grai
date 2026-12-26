package geist

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
)

const systemFile = "cfg/system.txt"

// Copy copies a whole agent to another drive, or to the same one under a new
// name. Files the layout doesn't know are copied too. Backups stay where they
// are, and links and devices are never copied.
func (a *Agent) Copy(to *Drive, name string) (*Agent, error) {
	name = SafeName(strings.ToLower(name))
	if name == "" || len(name) > 60 {
		return nil, ErrName
	}
	b := to.Agent(name)
	if b.exists() {
		return nil, fmt.Errorf("there is already an agent called %s there", b.Title())
	}
	if err := to.prepare(); err != nil {
		return nil, err
	}
	return b, a.copyTo(b)
}

// copyTo copies system.txt last. A folder without it is not an agent, so a
// copy that was interrupted never shows up as one.
func (a *Agent) copyTo(b *Agent) error {
	system, err := a.d.Read(a.p(systemFile))
	if err != nil {
		return err
	}
	b.clear() // leftovers of an interrupted copy
	err = b.d.mkdir(b.p("cfg"))
	if err == nil {
		err = copyDir(a.d, b.d, a.dir, b.dir, true)
	}
	// Texts it shared with others in agents/ go along, into its own cfg/.
	for _, n := range a.Prefs().Prepend {
		if s, e := a.d.Read("agents/" + n); err == nil && plainName(n) && n != HowToFile && e == nil && !a.d.Exists(a.p("cfg/"+n)) {
			err = b.d.Write(b.p("cfg/"+n), s)
		}
	}
	if err == nil {
		err = b.d.Write(b.p(systemFile), system)
	}
	if err != nil {
		b.clear()
	}
	return friendly(err)
}

// Backup saves a dated copy in backups/, inside the folder that has the
// agent's name on that drive. The agent itself may live elsewhere.
func (a *Agent) Backup(to *Drive, now time.Time) (when string, err error) {
	if err := to.prepare(); err != nil {
		return "", err
	}
	when = now.Format("2006-01-02-1504")
	b := to.Agent(a.Name).backup(when)
	for i := 2; b.exists(); i++ {
		when = fmt.Sprintf("%s-%d", now.Format("2006-01-02-1504"), i)
		b = to.Agent(a.Name).backup(when)
	}
	return when, a.copyTo(b)
}

func (a *Agent) backup(when string) *Agent {
	return &Agent{Name: a.Name, d: a.d, dir: a.p("backups/" + when)}
}

// Backups lists all backups on the drive, by agent and date.
func (d *Drive) Backups() (out [][2]string) {
	for _, n := range d.names("agents", true) {
		a := d.Agent(n)
		for _, when := range d.names(a.p("backups"), true) {
			if a.backup(when).exists() {
				out = append(out, [2]string{n, when})
			}
		}
	}
	return
}

// Restore copies a backup on this drive to where the agent shall live.
func (d *Drive) Restore(name, when string, to *Drive) (*Agent, error) {
	if !plainName(name) || !plainName(when) {
		return nil, ErrName
	}
	return d.Agent(name).backup(when).Copy(to, name)
}

func copyDir(from, to *Drive, src, dst string, top bool) error {
	if err := to.mkdir(dst); err != nil {
		return err
	}
	if err := from.real(src + "/"); err != nil {
		return err
	}
	f, err := from.root.Open(src)
	if err != nil {
		return err
	}
	ents, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return err
	}
	for _, e := range ents {
		s, d := path.Join(src, e.Name()), path.Join(dst, e.Name())
		switch {
		case strings.HasPrefix(e.Name(), tmpPrefix):
		case top && e.Name() == "backups":
		case path.Base(src) == "cfg" && e.Name() == "system.txt": // copied last
		case e.IsDir():
			err = copyDir(from, to, s, d, false)
		case e.Type().IsRegular():
			err = copyFile(from, to, s, d)
		}
		if err != nil {
			return err
		}
	}
	return to.sync(dst)
}

func copyFile(from, to *Drive, src, dst string) error {
	r, err := from.root.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := to.root.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer w.Close()
	h, back := sha256.New(), sha256.New()
	if _, err = io.Copy(io.MultiWriter(w, h), r); err != nil {
		return err
	}
	if err = w.Sync(); err != nil {
		return err
	}
	if _, err = w.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err = io.Copy(back, w); err != nil {
		return err
	}
	if string(h.Sum(nil)) != string(back.Sum(nil)) {
		return errors.New("the copy of " + path.Base(src) + " differs from the original")
	}
	return nil
}

// Delete removes the agent and everything it remembers, except backups.
func (a *Agent) Delete() error {
	// Without system.txt it is no longer an agent, so start there.
	if err := a.d.Remove(a.p(systemFile)); err != nil {
		return err
	}
	return a.clear()
}

func (a *Agent) clear() error {
	if err := a.d.real(a.dir + "/"); err != nil {
		return err
	}
	f, err := a.d.root.Open(a.dir)
	if err != nil {
		return nil
	}
	ents, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return err
	}
	kept := false
	for _, e := range ents {
		if e.Name() == "backups" {
			kept = true
		} else if err := a.d.root.RemoveAll(a.p(e.Name())); err != nil {
			return friendly(err)
		}
	}
	if !kept {
		if err := a.d.root.Remove(a.dir); err != nil {
			return friendly(err)
		}
	}
	return friendly(a.d.sync(path.Dir(a.dir)))
}
