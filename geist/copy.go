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
)

// Copy copies a whole agent to another drive, or to the same one under a new
// name. Files the layout doesn't know are copied too. Links and devices are
// not. The copy only appears under its name when it is complete and checked.
func (a *Agent) Copy(to *Drive, name string) (*Agent, error) {
	name = SafeName(strings.ToLower(name))
	if name == "" || len(name) > 60 {
		return nil, ErrName
	}
	b := to.Agent(name)
	if _, err := to.root.Lstat("agents/" + name); err == nil {
		return nil, fmt.Errorf("there is already an agent called %s there", b.Title())
	}
	if err := to.root.MkdirAll("agents", 0o755); err != nil {
		return nil, friendly(err)
	}
	if !to.Exists("README.txt") {
		if err := to.Write("README.txt", readme); err != nil {
			return nil, err
		}
	}
	tmp := "agents/" + tmpPrefix + name
	to.root.RemoveAll(tmp)
	err := copyDir(a.d, to, "agents/"+a.Name, tmp)
	if err == nil {
		err = to.root.Rename(tmp, "agents/"+name)
	}
	if err != nil {
		to.root.RemoveAll(tmp)
		return nil, friendly(err)
	}
	return b, friendly(to.sync("agents"))
}

func copyDir(from, to *Drive, src, dst string) error {
	if err := to.root.Mkdir(dst, 0o755); err != nil {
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
		case e.IsDir():
			err = copyDir(from, to, s, d)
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

// Delete removes the agent and everything in its folder.
func (a *Agent) Delete() error {
	// Taking the name away first means a half-deleted agent never shows up.
	gone := "agents/" + tmpPrefix + a.Name
	a.d.root.RemoveAll(gone)
	if err := a.d.root.Rename("agents/"+a.Name, gone); err != nil {
		return friendly(err)
	}
	if err := a.d.root.RemoveAll(gone); err != nil {
		return friendly(err)
	}
	return friendly(a.d.sync("agents"))
}
