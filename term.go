package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"
)

// settled waits a moment for the first look at the drives after a cold start.
func settled(c Client) (View, error) {
	v, err := c.state()
	for i := 0; i < 15 && err == nil && len(v.Agents) == 0; i++ {
		time.Sleep(100 * time.Millisecond)
		v, err = c.state()
	}
	return v, err
}

func (v View) agent(id string) *AgentInfo {
	for i := range v.Agents {
		if v.Agents[i].ID == id {
			return &v.Agents[i]
		}
	}
	return nil
}

func (v View) drive(id string) (d Drive) {
	for _, d := range v.Drives {
		if d.ID == id {
			return d
		}
	}
	return
}

// pick finds the agent to start with: the last one used, or the first.
func (v View) pick() *AgentInfo {
	if a := v.agent(v.Last); a != nil && a.Status == "allowed" {
		return a
	}
	for i := range v.Agents {
		if v.Agents[i].Status == "allowed" {
			return &v.Agents[i]
		}
	}
	return nil
}

func listAgents(v View) {
	n := 0
	for _, d := range v.Drives {
		if d.Dev == "" && len(v.Drives) > 1 && !slices.ContainsFunc(v.Agents, func(a AgentInfo) bool { return a.Drive == d.ID }) {
			continue
		}
		where := d.Kind
		if d.FRAM {
			where += ", F-RAM"
		}
		if d.Label == "This computer" {
			where = d.Dir
		}
		if d.Blank {
			fmt.Printf("%s: no file system yet, see docs/drives.md\n", d.Label)
			continue
		}
		if d.Dev != "" {
			where += fmt.Sprintf(", %s free of %s", human(d.Free), human(d.Size))
		}
		fmt.Printf("%s (%s)\n", d.Label, where)
		empty := true
		for _, a := range v.Agents {
			if a.Drive != d.ID {
				continue
			}
			n++
			empty = false
			note := a.Model
			switch a.Status {
			case "new", "declined":
				note = "waiting for your permission"
			case "changed":
				note = "instructions have changed, waiting for your permission"
			}
			fmt.Printf("  %d. %-16s %s\n", n, a.Title, note)
		}
		if empty {
			fmt.Println("  no agent here yet")
		}
	}
}

func listModels(v View) {
	for _, g := range v.GPUs {
		fmt.Printf("Graphics card: %s, %d GB\n", g.Name, (g.MB+512)/1024)
	}
	if len(v.Models) > 0 {
		fmt.Println("Installed:")
	}
	for _, m := range v.Models {
		size := ""
		if m.Size > 0 {
			size = human(m.Size)
		}
		from := map[string]string{"hf": "in the Hugging Face cache", "ollama": "in Ollama's store", "folder": "in grai's folder", "server": "on your server"}[m.Source]
		mark := " "
		if m.Name == v.Default {
			mark = "*"
		}
		fmt.Printf("%s %-36s %9s  %s\n", mark, m.Name, size, from)
	}
	fmt.Println("To download, with grai get NAME:")
	for _, s := range v.Suggest {
		best := ""
		if s.Best {
			best = ", suits this computer"
		}
		fmt.Printf("  %-36s %6.1f GB  %s%s\n", s.Name, s.GB, s.About, best)
	}
	fmt.Println("  or anything else: hf:owner/repo, ollama:name\nAgents need a model that can call tools, or they can't remember.")
}

func newAgent(c Client, args []string) error {
	v, err := settled(c)
	if err != nil {
		return err
	}
	name := arg(args, 0)
	if name == "" {
		fmt.Print("What is the agent's name? ")
		name, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		name = strings.TrimSpace(name)
	}
	d, err := v.place(arg(args, 1))
	if err != nil {
		return err
	}
	var id string
	if err := c.post("new", Request{Drive: d.ID, Name: name}, &id); err != nil {
		return err
	}
	_, name, _ = strings.Cut(id, "/")
	shown := name
	if strings.Contains(name, " ") {
		shown = quote(name)
	}
	fmt.Printf("%s is ready, on %s. Start talking with: grai\nTo say who it is and how it should behave: grai edit %s\n", name, d.Label, shown)
	return nil
}

func say(c Client, text string) error {
	if st, _ := os.Stdin.Stat(); st.Mode()&(os.ModeNamedPipe|os.ModeCharDevice) == os.ModeNamedPipe || st.Mode().IsRegular() && st.Size() > 0 {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		text = strings.TrimSpace(text + "\n\n" + string(b))
	}
	v, err := settled(c)
	if err != nil {
		return err
	}
	id := ""
	if a := v.pick(); a != nil {
		id = a.ID
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ev, err := c.events(ctx)
	if err != nil {
		return err
	}
	if err := c.post("chat", Request{Agent: id, Text: text}, nil); err != nil {
		return err
	}
	for e := range ev {
		if e.Agent != id {
			continue
		}
		switch e.Type {
		case "delta":
			fmt.Print(e.Text)
		case "step":
			if e.Step.State == "running" {
				fmt.Fprintln(os.Stderr, "\n["+e.Text+"]")
			}
		case "action", "notice", "asks":
			fmt.Fprintln(os.Stderr, "\n["+e.Text+"]")
		case "error":
			return bad(e.Text)
		case "done":
			fmt.Println()
			return nil
		}
	}
	return bad("the connection to grai's background process was lost")
}

const termHelp = `  /agents          who is here          /use N        talk to another agent
  /allow [N|all]   let an agent in      /tasks yes|no scheduled tasks
  /memory          what it remembers    /undo         take back the last memory
  /model [NAME]    show or change       /prefer       save it as the agent's preference
  /send yes|no     message to another agent
  /open yes|always|no  a web page that the agent wants to open
  /access          who may read whose memory
  /allow NAME read NAME, /deny NAME read NAME
  /window          open the window      /clear        empty the conversation
  /context [N]     how full it is, or set its length
  /compact         summarise the older part of the conversation
  /retry           answer again         /edit TEXT    change your last message
  /now             send what waits now
  /quit            or Ctrl+D
Ctrl+C stops an answer. What you write during one is sent when it is done.`

// chat is the terminal interface. It shows the same conversation as the
// window, live, because both listen to the same events.
func chat(c Client) error {
	v, err := settled(c)
	if err != nil {
		return err
	}
	tty := false
	if st, err := os.Stdout.Stat(); err == nil {
		tty = st.Mode()&os.ModeCharDevice != 0
	}
	dim := func(s string) string {
		if tty {
			return "\033[2m" + s + "\033[0m"
		}
		return s
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ev, err := c.events(ctx)
	if err != nil {
		return err
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	intr := make(chan os.Signal, 1)
	signal.Notify(intr, os.Interrupt)

	cur, busy, mine, midline, lastUndo := "", false, false, false, ""
	left := false // an agent has just gone, and nobody takes its place unasked
	asked := map[string]bool{}
	who := func() string {
		if a := v.agent(cur); a != nil {
			return a.Title
		}
		return "grai"
	}
	wipe := func() { // clear the prompt or the dots on the current line
		if tty {
			fmt.Print("\r\033[K")
		}
	}
	note := func(s string) {
		if midline || !busy {
			if midline {
				fmt.Println()
			} else {
				wipe()
			}
		}
		midline = false
		fmt.Println(dim(s))
	}
	ready := func() { fmt.Print("> ") }
	show := func(a *AgentInfo) {
		cur = ""
		if a == nil {
			if len(v.Agents) > 0 {
				return // the questions that follow say what to do
			}
			note("No agent is here, so this conversation will be forgotten. Plug in a drive, or make one with: grai new NAME")
			return
		}
		cur = a.ID
		var ms []struct {
			Name, Text string
			Mine       bool
		}
		c.post("messages", Request{Agent: cur}, &ms)
		if len(ms) > 6 {
			ms = ms[len(ms)-6:]
		}
		for _, m := range ms {
			fmt.Printf("%s %s\n", dim(m.Name+":"), m.Text)
		}
		note(a.Title + " is here, on " + v.drive(a.Drive).Label + ".")
		if a.ModelNote != "" {
			note(a.ModelNote)
		}
		if a.Unread > 0 {
			note(fmt.Sprintf("Messages in the inbox: %d. They are read with your next message.", a.Unread))
		}
	}
	// questions shows what waits for the user's decision, once each.
	questions := func() {
		n := 0
		for i, a := range v.Agents {
			key := a.ID + a.Status + a.TaskStatus
			if (a.Status == "new" || a.Status == "changed") && !asked[key] {
				asked[key] = true
				if n++; n <= 3 {
					what := "holds " + a.Title
					if a.Status == "changed" {
						what = "holds " + a.Title + ", whose instructions have changed"
					}
					note(fmt.Sprintf("%s %s:\n  %s\nAllow %s here? /allow %d", v.drive(a.Drive).Label, what,
						strings.ReplaceAll(clip(a.Instructions, 400), "\n", "\n  "), a.Title, i+1))
				}
			}
			if a.Status == "allowed" && a.TaskStatus == "ask" && a.ID == cur && !asked[key] {
				asked[key] = true
				for _, t := range a.Tasks {
					note(fmt.Sprintf("%s would like to run a task %s:\n  %s", a.Title, t.When, strings.ReplaceAll(clip(t.Text, 400), "\n", "\n  ")))
				}
				note("Allow this on this computer? /tasks yes or /tasks no")
			}
			for _, w := range a.Wishes {
				if a.Status == "allowed" && !asked[a.ID+w] {
					asked[a.ID+w] = true
					whose := w + "'s memory"
					if w == everyone {
						whose = "everyone's memory"
					}
					note(fmt.Sprintf("%s would like to read %s. To agree: /allow %s read %s", a.Title, whose, a.Name, w))
				}
			}
		}
		if n > 3 {
			note(fmt.Sprintf("%d more agents are waiting. See /agents, or let them all in with /allow all", n-3))
		}
		for _, o := range v.Opening {
			if !asked[o.ID] {
				asked[o.ID] = true
				s := fmt.Sprintf("%s wants to open this page:\n  %s\n", o.From, o.URL)
				if o.Sends {
					s += "The whole address is sent to " + o.Site + ".\n"
				}
				note(s + "Open it? /open yes, /open always (for " + o.Site + ") or /open no")
			}
		}
		for _, p := range v.Pending {
			if !asked[p.ID] {
				asked[p.ID] = true
				note(fmt.Sprintf("%s wants to leave a message for %s:\n  %s\nDeliver it? /send yes or /send no", p.From, p.To, strings.ReplaceAll(p.Text, "\n", "\n  ")))
			}
		}
	}
	if !v.Engine && len(v.Models) == 0 {
		note("There is no engine or model yet. Run: grai setup")
	} else if len(v.Models) == 0 {
		note("There is no model yet. Run: grai get")
	}
	show(v.pick())
	questions()
	fmt.Println(dim("/help shows the commands"))
	ready()

	for {
		select {
		case <-intr:
			if !busy {
				fmt.Println()
				return nil
			}
			var back string
			c.post("stop", Request{Agent: cur}, &back)
			if back != "" {
				note("Not sent: " + back)
			}
		case l, ok := <-lines:
			if !ok {
				fmt.Println()
				return nil
			}
			l = strings.TrimSpace(l)
			if l == "" {
				ready()
				continue
			}
			if !strings.HasPrefix(l, "/") {
				mine = mine || !busy
				if err := c.post("chat", Request{Agent: cur, Text: l}, nil); err != nil {
					note(err.Error())
					mine = false
					ready()
				} else if busy {
					midline = false
				}
				continue
			}
			word, arg, _ := strings.Cut(l, " ")
			arg = strings.TrimSpace(arg)
			choose := func() *AgentInfo {
				for i := range v.Agents {
					if fmt.Sprint(i+1) == arg || strings.EqualFold(v.Agents[i].Name, arg) {
						return &v.Agents[i]
					}
				}
				return nil
			}
			if (word == "/allow" || word == "/deny") && (strings.Contains(arg, " read ") || strings.HasSuffix(arg, " run") || strings.HasSuffix(arg, " web")) || word == "/access" {
				if err := manage(c, word[1:], strings.Fields(arg)); err != nil {
					note(err.Error())
				}
				ready()
				continue
			}
			var err error
			switch word {
			case "/quit", "/exit", "/q":
				return nil
			case "/help":
				fmt.Println(termHelp)
			case "/agents":
				listAgents(v)
			case "/use":
				if a := choose(); a == nil {
					err = bad("which one? /agents shows the numbers")
				} else if a.Status != "allowed" {
					err = bad(a.Title + " needs your permission first: /allow " + arg)
				} else {
					show(a)
					questions()
				}
			case "/allow":
				var first *AgentInfo
				waiting := 0
				for _, a := range v.Agents {
					if a.Status != "allowed" {
						waiting++
					}
				}
				for i := range v.Agents {
					a := &v.Agents[i]
					if a.Status == "allowed" || !(arg == "all" || arg == "" && waiting == 1 || choose() == a) {
						continue
					}
					if err = c.post("allow", Request{Agent: a.ID, Yes: true}, nil); err != nil {
						break
					}
					if first == nil {
						first = a
					}
				}
				if first == nil && err == nil {
					err = bad("say which one: /allow NUMBER or /allow all")
				}
				id := ""
				if first != nil {
					id = first.ID
				}
				v, _ = c.state()
				if a := v.agent(id); a != nil && (cur == "" || arg != "all") {
					show(a)
				}
				questions()
			case "/tasks":
				if arg != "yes" && arg != "no" {
					err = bad("/tasks yes or /tasks no")
				} else {
					err = c.post("tasks", Request{Agent: cur, Yes: arg == "yes"}, nil)
				}
			case "/open":
				answer, ok := map[string]string{"yes": "once", "always": "always", "no": ""}[arg]
				if len(v.Opening) == 0 {
					err = bad("no page is waiting")
				} else if !ok {
					err = bad("/open yes, /open always or /open no")
				} else {
					err = c.post("open", Request{ID: v.Opening[0].ID, Text: answer}, nil)
				}
			case "/send":
				if len(v.Pending) == 0 {
					err = bad("no message is waiting")
				} else {
					p := v.Pending[0]
					to := ""
					if arg != "no" {
						to = p.Choices[0]
						if len(p.Choices) > 1 {
							a := choose()
							if a == nil {
								err = bad("several agents have that name. Say which one: /send NUMBER from /agents")
								break
							}
							to = a.ID
						} else if arg != "yes" {
							err = bad("/send yes or /send no")
							break
						}
					}
					err = c.post("send", Request{ID: p.ID, Agent: to}, nil)
				}
			case "/memory":
				var s string
				if err = c.post("read", Request{Agent: cur, Name: "memory"}, &s); err == nil {
					if s = strings.TrimSpace(s); s == "" {
						s = "Nothing yet."
					}
					fmt.Println(s)
				}
			case "/context":
				if arg != "" {
					if err = c.post("configure", Request{Name: "context", Text: arg}, nil); err != nil {
						break
					}
				}
				var u Usage
				if err = c.post("usage", Request{Agent: cur}, &u); err == nil {
					fmt.Print(u.text())
				}
			case "/compact":
				err = c.post("compact", Request{Agent: cur}, nil)
			case "/undo":
				if lastUndo == "" {
					err = bad("there is nothing to undo")
				} else if err = c.post("undo", Request{ID: lastUndo}, nil); err == nil {
					lastUndo = ""
				}
			case "/model":
				if arg == "" {
					listModels(v)
				} else if err = c.post("model", Request{Agent: cur, Name: arg}, nil); err == nil {
					note("Now using " + arg + ". The conversation goes on.")
				}
			case "/prefer":
				if err = c.post("prefer", Request{Agent: cur}, nil); err == nil {
					note("Saved as " + who() + "'s preference.")
				}
			case "/now":
				err = c.post("now", Request{Agent: cur}, nil)
			case "/retry", "/edit":
				var ms []struct {
					Text string
					Mine bool
				}
				if err = c.post("messages", Request{Agent: cur}, &ms); err != nil {
					break
				}
				n := 1
				for n <= len(ms) && !ms[len(ms)-n].Mine {
					n++
				}
				if n > len(ms) {
					err = bad("there is no message yet")
					break
				}
				before := ms[len(ms)-n].Text
				text := before
				if word == "/edit" {
					text = arg
				}
				if err = c.post("again", Request{Agent: cur, Before: before, Text: text, N: n}, nil); err == nil {
					mine = true
					continue
				}
			case "/window":
				err = c.post("window", Request{Env: desktopEnv()}, nil)
			case "/clear":
				err = c.post("clear", Request{Agent: cur}, nil)
			default:
				err = bad("unknown command. /help shows them all")
			}
			if err != nil {
				note(err.Error())
			}
			ready()
		case e, ok := <-ev:
			if !ok {
				return bad("grai's background process has stopped")
			}
			switch e.Type {
			case "state":
				if v, err = c.state(); err != nil {
					return err
				}
				if !busy {
					had := len(asked)
					if cur == "" && !left {
						if a := v.pick(); a != nil {
							show(a)
							questions()
							ready()
							continue
						}
					}
					if questions(); len(asked) != had {
						ready()
					}
				}
				continue
			case "arrived":
				left = false
				if v, _ = c.state(); cur == "" && !busy {
					if a := v.agent(e.Agent); a != nil && a.Status == "allowed" {
						show(a)
						questions()
						ready()
					}
				} else if e.Text == "front" && !busy {
					// You may have half a message typed, so nothing changes by itself.
					note(e.Name + " is here. To talk: /use " + strings.ToLower(e.Name))
					ready()
				}
				continue
			case "moved":
				if e.Agent == cur {
					cur = e.Text
					v, _ = c.state()
					if a := v.agent(cur); a != nil {
						note(a.Title + " now lives on " + v.drive(a.Drive).Label + ".")
						ready()
					}
				}
				continue
			case "gone":
				if e.Agent == cur {
					busy, cur, left = false, "", true
					note(e.Name + " has left.")
					ready()
				}
				continue
			}
			if e.Agent != cur || e.Name == "model" || e.Name == "engine" {
				continue
			}
			switch e.Type {
			case "user":
				if !mine {
					note(e.Name + ": " + e.Text)
				}
				busy = true
				if tty {
					fmt.Print(dim("..."))
				}
			case "delta":
				if !midline {
					wipe()
				}
				fmt.Print(e.Text)
				midline = true
			case "loading", "waiting", "status":
				note(e.Text + "...")
			case "step":
				if e.Step.State == "running" {
					note("> " + e.Text)
				} else {
					ls := strings.Split(e.Step.Result, "\n")
					more := ""
					if len(ls) > 6 {
						more = fmt.Sprintf("\n  (%d more lines)", len(ls)-6)
						ls = ls[:6]
					}
					note("  " + strings.Join(ls, "\n  ") + more)
				}
			case "action":
				if e.Undo != "" {
					lastUndo = e.Undo
					note(e.Text + "  (/undo)")
				} else {
					note(e.Text)
				}
			case "undone":
				note("Undone.")
			case "queued":
				if e.Text != "" {
					note("Waiting to be sent: " + clip(e.Text, 200) + "  (/now)")
				}
			case "reload":
				note("The earlier answer stays.")
			case "notice", "error", "asks":
				note(e.Text)
			case "done":
				if midline {
					fmt.Println()
				} else {
					wipe()
				}
				busy, mine, midline = false, false, false
				v, _ = c.state()
				questions()
				ready()
			}
		}
	}
}
