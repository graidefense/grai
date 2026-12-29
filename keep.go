package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"crypto/rand"

	"graidefense.com/grai/geist"
)

// An agent's memory can hold files of any kind, also in subfolders. Unlike
// /work they are on the agent's drive, so they must be worth the space.

const (
	keepMost = 100 << 20 // the largest file
	undoMost = 16 << 20  // the largest one that is held for an undo
)

// listed gives the names with their sizes, for the model.
func listed(fs []geist.MemFile) (out []string) {
	for i, f := range fs {
		if i == 60 {
			return append(out, fmt.Sprintf("and %d more", len(fs)-i))
		}
		out = append(out, f.Name+" ("+human(f.Size)+")")
	}
	return
}

func (a *App) hasFile(id, name string) (yes bool) {
	a.with(id, func(_ AgentInfo, ag *geist.Agent) error {
		f, err := ag.OpenMem(name)
		if err == nil {
			f.Close()
		}
		yes = err == nil
		return nil
	})
	return
}

// notText tells an agent what it can do with a picture or the like.
func (a *App) notText(id, where string) string {
	a.mu.Lock()
	run := a.mayRun(a.agents[id])
	a.mu.Unlock()
	if run {
		return "(That is not a text file. Your commands can work on it: " + where + ")"
	}
	return "(That is not a text file. You could only work on it with commands, and you may not run any.)"
}

// isAgent says whether another agent has that name.
func (a *App) isAgent(id, name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.agents {
		if x.ID != id && (strings.EqualFold(x.Name, name) || strings.EqualFold(a.handle(x), name)) {
			return true
		}
	}
	return false
}

// reachText names the agents that a message can be left for. Without it an
// agent couldn't tell when to send one that had to wait.
func (a *App) reachText(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var names []string
	for _, x := range a.sorted() {
		if x.ID != id && x.Status == "allowed" && len(names) < 20 {
			names = append(names, x.Title)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "\n\nAgents here now, for whom you can leave a message: " + strings.Join(names, ", ") + "."
}

// fits refuses a file that would leave the drive without room for memories
// and conversations. A new version is written before the old one goes.
func fits(ag *geist.Agent, size int64) error {
	if size > keepMost {
		return fmt.Errorf("it has %s, and files in a memory may have up to %s", human(size), human(keepMost))
	}
	dir, err := ag.MemDir()
	if err != nil {
		return err
	}
	free, all, ok := diskSpace(dir)
	if !ok {
		return nil
	}
	if left := max(0, free-min(all/5, 1<<30)); size > left {
		return fmt.Errorf("it has %s, and there is room for %s. Some space stays free for memories and conversations", human(size), human(left))
	}
	return nil
}

// before reads what a file held, so that a change can be undone.
func before(ag *geist.Agent, name string) ([]byte, bool, error) {
	f, err := ag.OpenMem(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, undoMost+1))
	if err == nil && len(b) > undoMost {
		err = errors.New(name + " is too large to be replaced or deleted by an agent, because that couldn't be undone. You can do it in the Memory window")
	}
	return b, true, err
}

func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// noteFile tells the window about a change to a file, with an undo.
func (a *App) noteFile(id, say string, u undo) {
	u.agent, u.any = id, true
	key := rand.Text()
	a.saved(id)
	a.mu.Lock()
	a.undos[key] = u
	a.mu.Unlock()
	a.emit(Event{Type: "action", Agent: id, Text: say, Undo: key})
}

func undoFile(ag *geist.Agent, u undo) error {
	now := ""
	if f, err := ag.OpenMem(u.file); err == nil {
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		now = fmt.Sprintf("%x", h.Sum(nil))
	}
	if now != u.sum {
		return errors.New(u.file + " has changed since, so it can't be undone")
	}
	if !u.existed {
		return ag.RemoveMem(u.file)
	}
	return ag.SaveMem(u.file, bytes.NewReader(u.old))
}

// saveWork copies a file from /work into the agent's memory.
func (a *App) saveWork(id, file, to string) error {
	file = strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(file, "/work/")), "/")
	if to = strings.TrimPrefix(to, "/mem/"); to == "" {
		to = path.Base(file)
	}
	if to == "memory.txt" {
		return errors.New("memory.txt is changed with remember and forget")
	}
	if who, _, sub := strings.Cut(to, "/"); sub && a.isAgent(id, who) {
		return errors.New("you can't change another agent's files. Leave " + who + " a message instead")
	}
	w, err := openWork(id)
	if err != nil {
		return err
	}
	defer w.Close()
	if st, err := w.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return errors.New("there is no file " + file + " in /work")
	}
	f, err := w.OpenFile(file, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return a.keepFile(id, to, f, true)
}

// keepFile saves an open file in mem/. An agent's own change can be undone,
// and must not hold a password.
func (a *App) keepFile(id, name string, f *os.File, byAgent bool) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return a.with(id, func(in AgentInfo, ag *geist.Agent) error {
		if err := fits(ag, st.Size()); err != nil {
			return err
		}
		if byAgent {
			head := make([]byte, 1<<20)
			n, _ := f.ReadAt(head, 0)
			if head = head[:n]; !bytes.Contains(head, []byte{0}) && secret.Match(head) {
				return errSecret
			}
		}
		old, existed, err := before(ag, name)
		if err != nil {
			return err
		}
		h := sha256.New()
		if err := ag.SaveMem(name, io.TeeReader(io.LimitReader(f, st.Size()), h)); err != nil {
			return err
		}
		a.noteFile(id, "Saved in memory: "+name+" ("+human(st.Size())+")", undo{file: name, old: old, existed: existed, sum: fmt.Sprintf("%x", h.Sum(nil))})
		return nil
	})
}

// dropMem deletes one of the agent's files, with an undo.
func (a *App) dropMem(id, name string) error {
	if name = strings.TrimPrefix(name, "/mem/"); name == "memory.txt" {
		return errors.New("memory.txt is changed with remember and forget")
	}
	return a.with(id, func(_ AgentInfo, ag *geist.Agent) error {
		old, existed, err := before(ag, name)
		if err != nil {
			return err
		}
		if !existed {
			return errors.New("there is no such file")
		}
		if err := ag.RemoveMem(name); err != nil {
			return err
		}
		a.noteFile(id, "Deleted from memory: "+name, undo{file: name, old: old, existed: true})
		return nil
	})
}

// kept lists what the Memory window shows below memory.txt.
func (a *App) kept(id string) ([]geist.MemFile, error) {
	out := []geist.MemFile{}
	err := a.with(id, func(_ AgentInfo, ag *geist.Agent) error { out = append(out, ag.MemFiles()...); return nil })
	return out, err
}

// removeKept is the user's own delete. The window asks first.
func (a *App) removeKept(id, name string) error {
	if name == "memory.txt" {
		return geist.ErrName
	}
	err := a.with(id, func(_ AgentInfo, ag *geist.Agent) error { return ag.RemoveMem(name) })
	if err == nil {
		a.saved(id)
	}
	return err
}

// keepUpload adds a file that the user chose. It first arrives in a temporary
// file on this computer, so a slow or broken transfer never touches the drive.
func (a *App) keepUpload(id, name string, size int64, r io.Reader) (FileInfo, error) {
	name = strings.TrimLeft(geist.SafeName(path.Base(name)), "-")
	if name == "" || name == "memory.txt" {
		return FileInfo{}, geist.ErrName
	}
	if size > keepMost {
		return FileInfo{}, fmt.Errorf("it has %s, and files in a memory may have up to %s", human(size), human(keepMost))
	}
	a.mu.Lock()
	in := a.agents[id]
	ok := in != nil && in.Status == "allowed"
	a.mu.Unlock()
	if !ok {
		return FileInfo{}, errNoAgent
	}
	if err := os.MkdirAll(filesDir(), 0o700); err != nil {
		return FileInfo{}, err
	}
	f, err := os.CreateTemp(filesDir(), ".keep-")
	if err != nil {
		return FileInfo{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(r, keepMost+1))
	if err == nil && (n > keepMost || size >= 0 && n != size) {
		err = errors.New("the file didn't arrive completely")
	}
	if err != nil {
		return FileInfo{}, err
	}
	if a.hasFile(id, name) {
		return FileInfo{}, errors.New("there is a file with that name already. Delete it first, or rename yours")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return FileInfo{}, err
	}
	return FileInfo{Name: name, Size: n}, a.keepFile(id, name, f, false)
}
