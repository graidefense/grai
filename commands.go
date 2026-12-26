package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// cutWord splits arguments at a small word: "maxfield to KALT1" at "to".
func cutWord(args []string, word string) (before, after string) {
	i := slices.Index(args, word)
	if i < 0 {
		return strings.Join(args, " "), ""
	}
	return strings.Join(args[:i], " "), strings.Join(args[i+1:], " ")
}

var portSuffix = regexp.MustCompile(`^(.*) \((?:port )?(.+)\)$`)

// place finds a drive by what the owner typed. No name means the computer.
func (v View) place(s string) (Drive, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	var hits []Drive
	for _, d := range v.Drives {
		label := strings.ToLower(d.Label)
		if label == "this computer" {
			if s == "" || s == "computer" || s == "here" || s == "home" || s == label {
				return d, nil
			}
			continue
		}
		m := portSuffix.FindStringSubmatch(label)
		if s != "" && (s == label || s == d.Port || s == d.Dev || m != nil && (s == m[1] || s == m[2])) {
			hits = append(hits, d)
		}
	}
	switch len(hits) {
	case 1:
		if hits[0].Blank {
			return hits[0], fmt.Errorf("%s has no file system yet, see docs/drives.md", hits[0].Label)
		}
		return hits[0], nil
	case 0:
		return Drive{}, fmt.Errorf("there is no place called %q. grai agents shows them", s)
	}
	var names []string
	for _, d := range hits {
		names = append(names, d.Port)
	}
	return Drive{}, fmt.Errorf("several drives are called %q. Use the USB port instead: %s", s, strings.Join(names, ", "))
}

// find finds an agent by NAME or NAME@PLACE.
func (v View) find(s string) (AgentInfo, error) {
	name, where, at := strings.Cut(strings.TrimSpace(s), "@")
	var hits []AgentInfo
	for _, a := range v.Agents {
		if strings.EqualFold(a.Name, name) {
			hits = append(hits, a)
		}
	}
	if at {
		d, err := v.place(where)
		if err != nil {
			return AgentInfo{}, err
		}
		hits = slices.DeleteFunc(hits, func(a AgentInfo) bool { return a.Drive != d.ID })
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		if name == "" {
			return AgentInfo{}, bad("which agent? grai agents lists them")
		}
		return AgentInfo{}, fmt.Errorf("there is no agent called %s here. grai agents lists them", s)
	}
	var names []string
	for _, a := range hits {
		d := v.drive(a.Drive)
		w := d.Label
		if m := portSuffix.FindStringSubmatch(w); m != nil {
			w = m[2]
		} else if d.Dev == "" && w == "This computer" {
			w = "computer"
		}
		names = append(names, a.Name+"@"+w)
	}
	return AgentInfo{}, fmt.Errorf("there are several. Which one: %s?", strings.Join(names, ", "))
}

func sure(q string) bool {
	fmt.Print(q + " [y/N] ")
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "y" || s == "yes"
}

func manage(c Client, cmd string, args []string) error {
	v, err := settled(c)
	if err != nil {
		return err
	}
	switch cmd {
	case "access":
		return showAccess(c)
	case "backups":
		var bs []Backup
		if err := c.post("backups", Request{}, &bs); err != nil {
			return err
		}
		if len(bs) == 0 {
			fmt.Println("No backups yet. Make one with: grai backup NAME")
		}
		for _, b := range bs {
			fmt.Printf("%-16s %-18s %s\n", b.Name, b.When, b.Place)
		}
		return nil
	case "restore":
		who, where := cutWord(args, "to")
		name, when, _ := strings.Cut(who, " ")
		if a, err := v.find(name); where == "" && err == nil { // to where it lives now
			where = v.drive(a.Drive).Label
		}
		d, err := v.place(where)
		if err != nil {
			return err
		}
		q := Request{Name: name, ID: when, Drive: d.ID}
		for _, a := range v.Agents {
			if a.Drive == d.ID && strings.EqualFold(a.Name, name) {
				if !sure(fmt.Sprintf("%s is on %s now. Replace it? It is backed up first.", a.Title, d.Label)) {
					return nil
				}
				q.Yes = true
			}
		}
		var b Backup
		if err := c.post("restore", q, &b); err != nil {
			return err
		}
		fmt.Printf("Restored %s from %s to %s.\n", b.Name, b.When, d.Label)
		return nil
	case "allow", "deny":
		who, whom := cutWord(args, "to")
		a, err := v.find(who)
		if err != nil {
			return err
		}
		if whom == "" { // the agent itself, on this computer
			if cmd == "allow" && a.Status != "allowed" {
				fmt.Printf("%s's instructions:\n  %s\n", a.Title, strings.ReplaceAll(a.Instructions, "\n", "\n  "))
			}
			if err := c.post("allow", Request{Agent: a.ID, Yes: cmd == "allow"}, nil); err != nil {
				return err
			}
			if cmd == "allow" {
				fmt.Println(a.Title + " is allowed on this computer.")
				if a.Status == "changed" {
					fmt.Println("Its instructions had changed, so any access to other agents' memory has ended. See: grai access")
				}
			} else {
				fmt.Println(a.Title + " is no longer allowed on this computer.")
			}
			return nil
		}
		target, ok := strings.CutPrefix(whom, "read ")
		if !ok || target == "" {
			return fmt.Errorf("write it like this: grai %s %s to read NAME", cmd, a.Name)
		}
		id := everyone
		if target != everyone {
			if t, err := v.find(target); err == nil {
				id = t.ID
			} else if strings.Contains(err.Error(), "several") {
				return err
			} else if _, err := os.Lstat(strings.Fields(target)[0]); err == nil {
				// The shell has turned * into the names of the files here.
				return fmt.Errorf("there is no agent called %s here. If you meant every agent, put the star in quotes: grai %s %s to read '*'", clip(target, 60), cmd, a.Name)
			} else {
				id = target // it may be in the rules although its drive is away
			}
		}
		var leaks []string
		if err := c.post("read-access", Request{Agent: a.ID, Text: id, Yes: cmd == "allow"}, &leaks); err != nil {
			return err
		}
		if cmd == "allow" && id == everyone {
			fmt.Println(a.Title + " may now read everyone's memory, including agents you let in later.")
		} else if cmd == "allow" {
			fmt.Printf("%s may now read %s's memory.\n", a.Title, target)
		} else {
			if id == everyone {
				target = "anyone"
			}
			fmt.Printf("%s may no longer read %s's memory. What it has already written down stays with it.\n", a.Title, target)
		}
		for _, l := range leaks {
			fmt.Println("Note: " + l)
		}
		return nil
	}
	// move, copy, backup and remove start with an agent
	who, where := cutWord(args, "to")
	where, as := cutWord(strings.Fields(where), "as")
	a, err := v.find(who)
	if err != nil {
		return err
	}
	from := v.drive(a.Drive)
	if cmd == "remove" {
		if !sure(fmt.Sprintf("Delete %s from %s, with everything it remembers?", a.Title, from.Label)) {
			return nil
		}
		keep := sure("Keep a backup on this computer?")
		if err := c.post("remove", Request{Agent: a.ID, Yes: keep}, nil); err != nil {
			return err
		}
		fmt.Println(a.Title + " is gone from " + from.Label + ".")
		return nil
	}
	if where == "" && cmd != "backup" {
		return fmt.Errorf("where to? For example: grai %s %s to KALT1, or to computer", cmd, a.Name)
	}
	d, err := v.place(where)
	if err != nil {
		return err
	}
	if cmd == "backup" {
		q := Request{Agent: a.ID}
		if d.Dev != "" || d.Label != "This computer" {
			q.Drive = d.ID
		}
		var b Backup
		if err := c.post("backup", q, &b); err != nil {
			return err
		}
		fmt.Printf("Backed up %s as %s on %s.\n", a.Title, b.When, b.Place)
		return nil
	}
	if err := c.post(cmd, Request{Agent: a.ID, Drive: d.ID, Name: as}, nil); err != nil {
		return err
	}
	if as == "" {
		as = a.Title
	}
	if cmd == "move" {
		fmt.Printf("%s now lives on %s.\n", as, d.Label)
		return nil
	}
	fmt.Printf("Copied to %s as %s. From now on the two are separate agents, and what one learns the other doesn't know.\n", d.Label, as)
	return nil
}

func showAccess(c Client) error {
	var v AccessView
	if err := c.post("access", Request{}, &v); err != nil {
		return err
	}
	if len(v.Rows) == 0 {
		fmt.Println("No agent is allowed on this computer yet.")
	}
	for _, r := range v.Rows {
		reads := "only its own memory"
		if len(r.Reads) > 0 {
			reads = strings.Join(r.Reads, ", ")
		}
		if len(r.Asks) > 0 {
			reads += "  (asks for: " + strings.Join(r.Asks, ", ") + ")"
		}
		fmt.Printf("%-16s reads %s\n", r.Agent, reads)
	}
	for _, l := range v.Leaks {
		fmt.Println("Note: " + l)
	}
	return nil
}
