package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"graidefense.com/grai/geist"
)

// Rule says whose memory an agent may read. The default is nobody's. Reading
// covers mem/ only: never instructions, conversations or inboxes. No rule
// lets one agent change another.
type Rule struct {
	Everyone bool     `json:"everyone,omitempty"`
	Allow    []string `json:"allow,omitempty"` // agent keys
	Deny     []string `json:"deny,omitempty"`  // exceptions to everyone
	Run      bool     `json:"run,omitempty"`   // may run commands in the sandbox
	Web      bool     `json:"web,omitempty"`   // may open web pages, after asking
	Sites    []string `json:"sites,omitempty"` // except for these, which it always may
}

// everyone stands for all agents. A star can't be an agent's name, but any
// word could.
const everyone = "*"

func (r Rule) covers(key string) bool {
	if r.Everyone {
		return !slices.Contains(r.Deny, key)
	}
	return slices.Contains(r.Allow, key)
}

// setRule stores a rule, or nothing if it allows nothing.
func (a *App) setRule(key string, r Rule) {
	if r.Everyone || r.Run || r.Web || len(r.Allow) > 0 {
		a.st.Access[key] = r
	} else {
		delete(a.st.Access, key)
	}
}

// mayRead is the one place that decides. Both agents must be allowed on this
// computer, with the instructions the user saw. The caller holds a.mu.
func (a *App) mayRead(reader, target *AgentInfo) bool {
	return reader != nil && target != nil && reader.key != target.key &&
		reader.Status == "allowed" && target.Status == "allowed" && a.st.Access[reader.key].covers(target.key)
}

func (a *App) sorted() []*AgentInfo {
	var out []*AgentInfo
	for _, in := range a.agents {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		return a.drives[x.Drive].Label < a.drives[y.Drive].Label
	})
	return out
}

// handle is an agent's name, with its place when the name alone isn't enough.
func (a *App) handle(in *AgentInfo) string {
	for _, x := range a.agents {
		if x.ID != in.ID && strings.EqualFold(x.Name, in.Name) {
			d := a.drives[in.Drive]
			if d.Label == "This computer" {
				return in.Name + "@computer"
			}
			return in.Name + "@" + strings.ReplaceAll(d.Label, "/", "-")
		}
	}
	return in.Name
}

// sharedText tells an agent whose memory it may open.
func (a *App) sharedText(id string) string {
	a.mu.Lock()
	var others []*AgentInfo
	names := map[string]string{}
	for _, x := range a.sorted() {
		if a.mayRead(a.agents[id], x) {
			others = append(others, x)
			names[x.ID] = a.handle(x)
		}
	}
	a.mu.Unlock()
	if len(others) == 0 {
		return ""
	}
	s := "\n\nYou may read the memory of other agents, for example the file " + names[others[0].ID] + "/memory.txt with read_file. You can't change it. These are there:"
	for i, x := range others {
		if i == 20 {
			break
		}
		a.with(x.ID, func(_ AgentInfo, ag *geist.Agent) error {
			s += "\n" + names[x.ID] + ": " + strings.Join(append([]string{"memory.txt"}, listed(ag.MemFiles())...), ", ")
			return nil
		})
	}
	return s
}

// readOther opens a file in another agent's mem/, if the rules allow it.
func (a *App) readOther(id, who, file string) string {
	const no = "(you may not read that, or it doesn't exist)"
	a.mu.Lock()
	var target *AgentInfo
	n := 0
	for _, x := range a.agents {
		if a.mayRead(a.agents[id], x) && (strings.EqualFold(who, a.handle(x)) || strings.EqualFold(who, x.Name)) {
			target = x
			n++
		}
	}
	title := ""
	if n == 1 {
		title, who = target.Title, a.handle(target)
	}
	a.mu.Unlock()
	if n > 1 {
		return "(several agents have that name: use the longer form from the list)"
	}
	if n == 0 {
		return no
	}
	text := no
	err := a.with(target.ID, func(in AgentInfo, ag *geist.Agent) error {
		if fingerprint(ag) != in.print {
			return errors.New("changed")
		}
		s, err := readMem(ag, file)
		if err == nil {
			text = s
		} else if errors.Is(err, geist.ErrNotText) {
			text, err = a.notText(id, "/others/"+who+"/"+file), nil
		}
		return err
	})
	if err != nil {
		return no
	}
	a.saw(target.ID) // so that unplugging it clears the engine too
	a.emit(Event{Type: "action", Agent: id, Text: "Read " + title + "'s " + file})
	return text
}

func (a *App) wishes(in *AgentInfo) (out []string) {
	r := a.st.Access[in.key]
	for _, w := range in.wants {
		if w == everyone {
			if !r.Everyone {
				out = append(out, everyone)
			}
			continue
		}
		known := false
		for _, k := range append(append([]string{}, r.Allow...), r.Deny...) {
			known = known || strings.EqualFold(keyName(k), w)
		}
		if !known && !r.Everyone && w != in.Name && w == geist.SafeName(w) {
			out = append(out, w)
		}
	}
	return
}

func keyName(key string) string { return key[strings.LastIndexByte(key, '/')+1:] }

// setAccess changes whose memory an agent may read. It returns a warning if
// the change opens an indirect way.
func (a *App) setAccess(readerID, target string, yes bool) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	in := a.agents[readerID]
	if in == nil {
		return nil, errNoAgent
	}
	if in.Status != "allowed" {
		return nil, fmt.Errorf("%s isn't allowed on this computer yet. First: grai allow %s", in.Title, in.Name)
	}
	before := a.leaks()
	r := a.st.Access[in.key]
	r.Allow, r.Deny = slices.Clone(r.Allow), slices.Clone(r.Deny)
	same := func(k string) func(string) bool { return func(x string) bool { return x == k } }
	if target == everyone {
		r = Rule{Everyone: yes, Run: r.Run, Web: r.Web, Sites: r.Sites}
	} else {
		var key string
		if t := a.agents[target]; t != nil {
			key = t.key
		} else { // an agent that isn't plugged in, by the name it has in the rules
			var hits []string
			for _, k := range append(append([]string{}, r.Allow...), r.Deny...) {
				if strings.EqualFold(keyName(k), target) {
					hits = append(hits, k)
				}
			}
			if len(hits) != 1 {
				return nil, errors.New(target + " isn't here. Plug in its drive first")
			}
			key = hits[0]
		}
		if key == in.key {
			return nil, errors.New("an agent can always read its own memory")
		}
		r.Allow = slices.DeleteFunc(r.Allow, same(key))
		r.Deny = slices.DeleteFunc(r.Deny, same(key))
		if yes && !r.Everyone {
			r.Allow = append(r.Allow, key)
		}
		if !yes && r.Everyone {
			r.Deny = append(r.Deny, key)
		}
	}
	a.setRule(in.key, r)
	a.st.save()
	a.decide(in)
	var fresh []string
	for _, l := range a.leaks() {
		if !slices.Contains(before, l) {
			fresh = append(fresh, l)
		}
	}
	return fresh, nil
}

// leaks finds indirect ways: Carl reads Alan, Alan reads Greta. Carl can't
// open Greta's memory, but he sees whatever Alan writes down about it.
func (a *App) leaks() (out []string) {
	all := a.sorted()
	for _, x := range all {
		for _, y := range all {
			if !a.mayRead(x, y) {
				continue
			}
			var via []string
			for _, z := range all {
				if z != x && a.mayRead(y, z) && !a.mayRead(x, z) {
					via = append(via, a.handle(z))
				}
			}
			if len(via) > 0 {
				out = append(out, fmt.Sprintf("%s reads %s, and %s reads %s. What %s writes down about them can reach %s.",
					a.handle(x), a.handle(y), a.handle(y), join(via), a.handle(y), a.handle(x)))
			}
		}
	}
	return
}

// AccessView is the table that `grai access` prints.
type AccessView struct {
	Rows  []AccessRow `json:"rows"`
	Leaks []string    `json:"leaks"`
}

type AccessRow struct {
	Agent string   `json:"agent"`
	Reads []string `json:"reads"`
	Runs  bool     `json:"runs"`
	Web   bool     `json:"web"`
	Sites []string `json:"sites"`
	Asks  []string `json:"asks"`
}

func (a *App) accessView() AccessView {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := AccessView{Rows: []AccessRow{}, Leaks: a.leaks()}
	here := map[string]string{}
	for _, x := range a.sorted() {
		here[x.key] = a.handle(x)
	}
	name := func(k string) string {
		if n := here[k]; n != "" {
			return n
		}
		return keyName(k) + " (not here)"
	}
	for _, x := range a.sorted() {
		if x.Status != "allowed" {
			continue
		}
		row := AccessRow{Agent: a.handle(x), Asks: x.Wishes, Runs: a.st.Access[x.key].Run, Web: a.st.Access[x.key].Web, Sites: a.st.Access[x.key].Sites}
		r := a.st.Access[x.key]
		if r.Everyone {
			s := everyone
			for i, k := range r.Deny {
				if i == 0 {
					s += " except "
				} else {
					s += ", "
				}
				s += name(k)
			}
			row.Reads = []string{s}
		} else {
			for _, k := range r.Allow {
				row.Reads = append(row.Reads, name(k))
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}
