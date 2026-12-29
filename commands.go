package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"graidefense.com/grai/geist"
)

// arg returns the argument at i, or nothing.
func arg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

// forms says how each command is written. Names with spaces need quotes.
var forms = map[string]struct {
	max  int
	form string
}{
	"access": {0, "access"}, "backups": {0, "backups"},
	"new": {2, "new NAME [PLACE]"}, "move": {2, "move NAME PLACE"}, "copy": {3, "copy NAME PLACE [NEWNAME]"},
	"edit": {1, "edit NAME"}, "give": {1000, "give NAME FILE"}, "keep": {1000, "keep NAME FILE"}, "files": {1, "files NAME"},
	"backup": {2, "backup NAME [PLACE]"}, "restore": {3, "restore NAME [DATE] [PLACE]"}, "remove": {1, "remove NAME"},
	"allow": {3, "allow NAME [read NAME] or allow NAME run or allow NAME web"}, "deny": {3, "deny NAME [read NAME] or deny NAME run or deny NAME web"},
}

func check(cmd string, args []string) error {
	if f := forms[cmd]; len(args) > f.max {
		if len(args) > 3 && args[1] == "read" { // the shell turned * into file names
			return fmt.Errorf("for every agent, put the star in quotes: grai %s %s read '*'", cmd, args[0])
		}
		return fmt.Errorf("write it like this: grai %s", f.form)
	}
	return nil
}

var dateRe = regexp.MustCompile(`^\d{4}-\d\d-\d\d`)

var portSuffix = regexp.MustCompile(`^(.*) \((?:port )?(.+)\)$`)

// place finds a drive by what the user typed. No name means the computer.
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
	if err := check(cmd, args); err != nil {
		return err
	}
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
		name, when, where := arg(args, 0), arg(args, 1), arg(args, 2)
		if when != "" && !dateRe.MatchString(when) {
			if where != "" {
				return check(cmd, make([]string, 9))
			}
			when, where = "", when
		}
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
		a, err := v.find(arg(args, 0))
		if err != nil {
			return err
		}
		if len(args) == 1 { // the agent itself, on this computer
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
		if args[1] == "run" && len(args) == 2 {
			if err := c.post("run", Request{Agent: a.ID, Yes: cmd == "allow"}, nil); err != nil {
				return err
			}
			if cmd == "allow" {
				fmt.Printf("%s may now run commands, in a sandbox without network. Give it files with: grai give %s FILE\n", a.Title, a.Name)
			} else {
				fmt.Println(a.Title + " may no longer run commands.")
			}
			return nil
		}
		if args[1] == "web" && len(args) == 2 {
			if err := c.post("web", Request{Agent: a.ID, Yes: cmd == "allow"}, nil); err != nil {
				return err
			}
			if cmd == "allow" {
				fmt.Printf("%s may now ask to open web pages. You see each address first.\n", a.Title)
			} else {
				fmt.Println(a.Title + " may no longer open web pages.")
			}
			return nil
		}
		target := arg(args, 2)
		if args[1] != "read" || target == "" {
			return check(cmd, make([]string, 9))
		}
		id := everyone
		if target != everyone {
			if t, err := v.find(target); err == nil {
				id = t.ID
			} else if strings.Contains(err.Error(), "several") {
				return err
			} else if _, err := os.Lstat(target); err == nil {
				// The shell has turned * into the names of the files here.
				return fmt.Errorf("there is no agent called %s here. If you meant every agent, put the star in quotes: grai %s %s read '*'", target, cmd, a.Name)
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
	where, as := arg(args, 1), arg(args, 2)
	a, err := v.find(arg(args, 0))
	if err != nil {
		return err
	}
	if cmd == "edit" {
		return edit(c, a)
	}
	if cmd == "give" || cmd == "keep" {
		if len(args) < 2 {
			return check(cmd, make([]string, 1001))
		}
		for _, f := range args[1:] {
			if err := c.give(a.ID, f, cmd == "keep"); err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
	}
	if cmd == "files" || cmd == "keep" {
		var kept []geist.MemFile
		if err := c.post("kept", Request{Agent: a.ID}, &kept); err != nil {
			return err
		}
		if len(kept) > 0 {
			fmt.Println("In " + a.Title + "'s memory, on " + v.drive(a.Drive).Label)
			for _, f := range kept {
				fmt.Printf("  %-40s %9s\n", f.Name, human(f.Size))
			}
		}
		if cmd == "keep" {
			return nil
		}
	}
	if cmd == "files" || cmd == "give" {
		if v, err = c.state(); err != nil {
			return err
		}
		x := v.agent(a.ID)
		if x == nil || len(x.Files) == 0 {
			fmt.Println("There are no temporary files. Add some with: grai give " + a.Name + " FILE")
			return nil
		}
		fmt.Println(workDir(a.ID) + " (temporary)")
		for _, f := range x.Files {
			fmt.Printf("  %-40s %9s\n", f.Name, human(f.Size))
		}
		if !x.Runs {
			fmt.Printf("%s can't look into files yet. To let it: grai allow %s run\n", a.Title, a.Name)
		}
		return nil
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
		var bs []Backup
		c.post("backups", Request{}, &bs)
		if slices.ContainsFunc(bs, func(b Backup) bool { return b.Name == a.Name }) {
			fmt.Println("Backups remain. See: grai backups")
		}
		return nil
	}
	if where == "" && cmd != "backup" {
		return fmt.Errorf("where to? For example: grai %s %s KALT1, or computer", cmd, a.Name)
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
		if r.Runs {
			reads += "; runs commands in the sandbox"
		}
		if r.Web {
			reads += "; may ask to open web pages"
			if len(r.Sites) > 0 {
				reads += ", and always those of " + strings.Join(r.Sites, ", ")
			}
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

// edit opens an agent's instructions in the user's editor. Saving through
// grai keeps the permission, because the user made the change here.
func edit(c Client, a AgentInfo) error {
	if a.Status != "allowed" {
		return fmt.Errorf("%s isn't allowed on this computer yet. First: grai allow %s", a.Title, a.Name)
	}
	var before string
	if err := c.post("read", Request{Agent: a.ID, Name: "instructions"}, &before); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "grai-")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "system.txt")
	if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
		return err
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	for _, e := range editors {
		if _, err := exec.LookPath(e); editor == "" && err == nil {
			editor = e
		}
	}
	if editor == "" {
		return bad("no editor found. Set one, for example: export EDITOR=nano")
	}
	cmd := editorCommand(editor, file)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	after, rerr := os.ReadFile(file)
	if err == nil && rerr == nil && string(after) != before {
		err = c.post("write", Request{Agent: a.ID, Name: "instructions", Before: before, Text: string(after)}, nil)
		if err != nil { // don't lose what the user wrote
			return fmt.Errorf("%w. Your text is in %s", err, file)
		}
		fmt.Println("Saved. " + a.Title + " follows it from the next message.")
	} else if err == nil && rerr == nil {
		fmt.Println("Nothing changed.")
	}
	os.RemoveAll(dir)
	return err
}
