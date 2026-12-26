package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/machdyne/grai/geist"
)

// Managing agents is copying folders. An agent has one home, on the computer
// or on a drive, and is only ever changed there. Backups are copies that lie
// outside agents/, so nothing loads them.

func backupDir() string { return filepath.Join(dataDir(), "backups") }

// quietly waits until no agent is answering, so that files don't change while
// they are copied.
func (a *App) quietly(f func() error) error {
	select {
	case a.turn <- struct{}{}:
	case <-time.After(20 * time.Second):
		return errors.New("an agent is still answering. Try again when it has finished")
	}
	defer func() { <-a.turn }()
	return f()
}

func (a *App) place(id string) (Drive, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.drives[id]
	if !ok {
		return d, errGone
	}
	if d.ReadOnly {
		return d, geist.ErrReadOnly
	}
	return d, nil
}

// copyAgent copies an agent, or moves it when move is set. A move takes the
// owner's decisions with it. A copy is a new agent, and starts without access
// to anybody's memory.
func (a *App) copyAgent(id, drive, name string, move bool) (string, error) {
	newID := ""
	err := a.quietly(func() error {
		to, err := a.place(drive)
		if err != nil {
			return err
		}
		var from AgentInfo
		err = a.with(id, func(in AgentInfo, ag *geist.Agent) error {
			from = in
			if move {
				if _, err := a.place(in.Drive); err != nil {
					return fmt.Errorf("%s can't leave its place: %w", in.Title, err)
				}
			}
			if name == "" {
				name = in.Name
			}
			if in.Drive == to.ID && strings.EqualFold(geist.SafeName(name), in.Name) {
				return fmt.Errorf("%s is already there", in.Title)
			}
			g, err := to.open()
			if err != nil {
				return err
			}
			defer g.Close()
			b, err := ag.Copy(g, name)
			if err != nil {
				return err
			}
			name, newID = b.Name, to.ID+"/"+b.Name
			return nil
		})
		if err != nil {
			return err
		}
		a.adopt(from, to.key()+"/"+name, newID, move)
		a.scan(to)
		if !move {
			return nil
		}
		a.emit(Event{Type: "moved", Agent: id, Text: newID}) // open conversations follow
		err = a.with(id, func(_ AgentInfo, ag *geist.Agent) error { return ag.Delete() })
		if err != nil {
			err = fmt.Errorf("%s was copied, but the original couldn't be removed: %w", from.Title, err)
		}
		if src, e := a.place(from.Drive); e == nil {
			a.scan(src)
		}
		return err
	})
	return newID, err
}

// adopt carries what this computer decided about an agent to its new place.
func (a *App) adopt(from AgentInfo, key, newID string, move bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st
	// Whatever was decided about an earlier agent in that spot is void.
	delete(s.Access, key)
	delete(s.Allowed, key)
	delete(s.Tasks, key)
	delete(s.Model, key)
	if from.Status == "allowed" {
		s.Allowed[key] = from.print
	}
	if m, ok := s.Model[from.key]; ok {
		s.Model[key] = m
	}
	if move {
		if t, ok := s.Tasks[from.key]; ok {
			s.Tasks[key] = t
		}
		for k, v := range s.LastRun {
			if rest, ok := strings.CutPrefix(k, from.key+"|"); ok {
				s.LastRun[key+"|"+rest] = v
				delete(s.LastRun, k)
			}
		}
		if r, ok := s.Access[from.key]; ok {
			s.Access[key] = r
		}
		for k, r := range s.Access { // those who may read it still may
			for _, l := range []*[]string{&r.Allow, &r.Deny} {
				*l = slices.Clone(*l)
				for i := range *l {
					if (*l)[i] == from.key {
						(*l)[i] = key
					}
				}
			}
			s.Access[k] = r
		}
		if s.Last == from.key {
			s.Last = key
		}
		a.mem[newID] = a.mem[from.ID]
		a.drop(from.key)
	} else {
		a.unname(key)
	}
	s.save()
}

// drop removes every decision about an agent that is gone for good.
func (a *App) drop(key string) {
	delete(a.st.Allowed, key)
	delete(a.st.Tasks, key)
	delete(a.st.Model, key)
	delete(a.st.Access, key)
	a.unname(key)
}

func (a *App) unname(key string) {
	is := func(x string) bool { return x == key }
	for k, r := range a.st.Access {
		r.Allow = slices.DeleteFunc(slices.Clone(r.Allow), is)
		r.Deny = slices.DeleteFunc(slices.Clone(r.Deny), is)
		if !r.Everyone && len(r.Allow) == 0 {
			delete(a.st.Access, k)
		} else {
			a.st.Access[k] = r
		}
	}
}

// Backup is one saved copy of an agent.
type Backup struct {
	Name  string `json:"name"`
	When  string `json:"when"`
	Place string `json:"place"` // label
	dir   string
}

// backup copies an agent to backups/DATE/agents/NAME, on this computer or on
// a drive. That folder has the geist layout too, so it can be used by hand.
func (a *App) backup(id, drive string) (b Backup, err error) {
	err = a.quietly(func() error { b, err = a.backupNow(id, drive); return err })
	return
}

func (a *App) backupNow(id, drive string) (b Backup, err error) {
	base, label := backupDir(), "This computer"
	if drive != "" {
		d, err := a.place(drive)
		if err != nil {
			return b, err
		}
		if g, err := d.open(); err != nil { // the drive must really be there
			return b, err
		} else {
			g.Close()
		}
		base, label = filepath.Join(d.Dir, "backups"), d.Label
		if st, err := os.Lstat(base); err == nil && !st.IsDir() {
			return b, errors.New("backups on that drive is not a folder")
		}
	}
	when := time.Now().Format("2006-01-02-1504")
	dir := filepath.Join(base, when)
	err = a.with(id, func(in AgentInfo, ag *geist.Agent) error {
		for i := 2; exists(filepath.Join(dir, "agents", in.Name)); i++ {
			when = fmt.Sprintf("%s-%d", time.Now().Format("2006-01-02-1504"), i)
			dir = filepath.Join(base, when)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		g, err := geist.Open(dir)
		if err != nil {
			return err
		}
		defer g.Close()
		if _, err = ag.Copy(g, in.Name); err != nil {
			if es, _ := os.ReadDir(filepath.Join(dir, "agents")); len(es) == 0 {
				os.RemoveAll(dir)
			}
			return err
		}
		b = Backup{Name: in.Name, When: when, Place: label, dir: dir}
		return nil
	})
	return
}

func (a *App) backups() []Backup {
	type spot struct{ dir, label string }
	spots := []spot{{backupDir(), "This computer"}}
	a.mu.Lock()
	for _, id := range a.order {
		if d := a.drives[id]; d.Dev != "" {
			spots = append(spots, spot{filepath.Join(d.Dir, "backups"), d.Label})
		}
	}
	a.mu.Unlock()
	out := []Backup{}
	for _, s := range spots {
		ents, _ := os.ReadDir(s.dir)
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			g, err := geist.Open(filepath.Join(s.dir, e.Name()))
			if err != nil {
				continue
			}
			for _, ag := range g.Agents() {
				out = append(out, Backup{ag.Name, e.Name(), s.label, g.Path})
			}
			g.Close()
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].When > out[j].When })
	return out
}

// restore brings a backup back. An agent that is in the way is backed up and
// replaced, but only when the owner said so.
func (a *App) restore(name, when, drive string, replace bool) (Backup, error) {
	var b Backup
	for _, x := range a.backups() { // newest first
		if strings.EqualFold(x.Name, name) && (when == "" || x.When == when) {
			b = x
			break
		}
	}
	if b.dir == "" {
		return b, errors.New("there is no such backup. See: grai backups")
	}
	err := a.quietly(func() error {
		to, err := a.place(drive)
		if err != nil {
			return err
		}
		id := to.ID + "/" + b.Name
		a.mu.Lock()
		_, there := a.agents[id]
		a.mu.Unlock()
		if there {
			if !replace {
				return errThere
			}
			if _, err := a.backupNow(id, ""); err != nil {
				return err
			}
		}
		src, err := geist.Open(b.dir)
		if err != nil {
			return err
		}
		defer src.Close()
		g, err := to.open()
		if err != nil {
			return err
		}
		defer g.Close()
		if there {
			if err := g.Agent(b.Name).Delete(); err != nil {
				return err
			}
		}
		if _, err = src.Agent(b.Name).Copy(g, b.Name); err != nil {
			return err
		}
		a.scan(to)
		return nil
	})
	return b, err
}

var errThere = errors.New("an agent with that name is already there")

// remove deletes an agent for good. The owner may ask for a backup first.
func (a *App) remove(id string, keep bool) error {
	return a.quietly(func() error {
		if keep {
			if _, err := a.backupNow(id, ""); err != nil {
				return err
			}
		}
		var in AgentInfo
		err := a.with(id, func(x AgentInfo, ag *geist.Agent) error { in = x; return ag.Delete() })
		if err != nil {
			return err
		}
		a.mu.Lock()
		a.drop(in.key)
		a.st.save()
		d := a.drives[in.Drive]
		a.mu.Unlock()
		a.scan(d)
		return nil
	})
}
