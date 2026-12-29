package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Steps are what an agent does between your message and its answer: commands
// and web pages. The window shows each one as it happens, with its result.
// They aren't part of history.txt, which holds what was said. grai keeps the
// last ones in memory, so that the agent still knows them with your next
// message, and forgets them when the agent leaves.

type Step struct {
	ID     string `json:"id"`
	What   string `json:"what"`
	Result string `json:"result"`
	State  string `json:"state"` // running, done or failed
	Millis int64  `json:"millis"`
	at     time.Time
}

const (
	maxSteps  = 40 // in one exchange
	keepSteps = 12
)

// begin shows a step and returns the function that ends it.
func (a *App) begin(id, what string) func(result string, ok bool) {
	s := &Step{ID: rand.Text()[:10], What: what, State: "running", at: time.Now()}
	a.mu.Lock()
	if a.agents[id] != nil {
		ls := append(slices.Clone(a.steps[id]), s)
		a.steps[id] = ls[max(0, len(ls)-maxSteps):]
	}
	first := *s
	a.mu.Unlock()
	a.emit(Event{Type: "step", Agent: id, Text: what, Step: &first})
	return func(result string, ok bool) {
		a.mu.Lock()
		s.Result, s.State, s.Millis = clip(strings.TrimSpace(result), 4000), "done", time.Since(s.at).Milliseconds()
		if !ok {
			s.State = "failed"
		}
		last := *s
		a.mu.Unlock()
		a.emit(Event{Type: "step", Agent: id, Text: what, Step: &last})
	}
}

// recent tells the agent what it did for the messages before this one.
func (a *App) recent(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ls := a.steps[id]
	ls = ls[max(0, len(ls)-keepSteps):]
	if len(ls) == 0 {
		return ""
	}
	s := "\n\nWhat you did with your tools for earlier messages, the newest last:"
	for i, x := range ls {
		n := 80
		if i >= len(ls)-4 {
			n = 240
		}
		s += fmt.Sprintf("\n- %s\n  %s: %s", oneLine(x.What, 200), x.State, oneLine(x.Result, n))
	}
	return s
}

func oneLine(s string, n int) string { return clip(strings.Join(strings.Fields(s), " "), n) }

// circle notices an agent that goes in circles: the same command, with the
// same result, for the third time.
type circle struct {
	command, result string
	n               int
}

func (c *circle) turning(command string) bool { return c.n >= 2 && c.command == command }

func (c *circle) note(command, result string) {
	if c.command == command && c.result == result {
		c.n++
		return
	}
	c.command, c.result, c.n = command, result, 1
}

// workHelp is how an agent with tools is told to work. The user can change it
// in the settings.
const workHelp = `How to work on a task with several steps: first say in one or two lines what you plan. Then do one step at a time, and say in a few words what each is for. Call the tool in the same answer in which you say it: an answer without a tool call ends your work. Read every result before the next step. If something fails, find out why and try another way. Go on until the task is done, without asking whether you should. Before you say that it is done, check the result, for example by looking at the file you made. Say plainly what you couldn't do.`

const nudge = "You said what you will do next, but you didn't call a tool, so nothing has happened yet. Do it now: call the tool. If there is nothing left to do, or you can't do it, say so in one sentence."

var (
	promise = regexp.MustCompile(`(?i)\b(i will|i['’]ll|i am going to|i['’]m going to|let me|let['’]s|ich werde|ich (?:lese|öffne|schaue|prüfe|suche|beginne))\b[^.?!\n]{0,60}\b(now|next|first|start|begin|proceed|continue|read|open|look|check|run|search|fetch|examine|analy[sz]e|process|jetzt|nun|zuerst|als nächstes)\b[^?]*$`)
	offer   = regexp.MustCompile(`(?i)\b(if you|let me know|when you|once you|whenever|would you|wenn du|wenn sie|sobald)\b`)
)

// announces says whether an answer ends with something that the agent is
// about to do. Small models often stop there, without a tool call.
func announces(s string) bool {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n\n"); i >= 0 {
		s = s[i:]
	}
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[len(s)-300:], "")
	}
	return promise.MatchString(s) && !offer.MatchString(s)
}

// habits is what the user made of it. The caller doesn't hold a.mu.
func (a *App) habits() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.Work != nil {
		return *a.cfg.Work
	}
	return workHelp
}

// Prompt is everything that a model is given before the conversation.
type Prompt struct {
	Text  string `json:"text"`
	Tools []Tool `json:"tools"`
}

type Tool struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// prompt shows the exact text that an agent's model would read now.
func (a *App) prompt(id string) (Prompt, error) {
	p := Prompt{Tools: []Tool{}}
	a.mu.Lock()
	in := a.agents[id]
	if in == nil {
		a.mu.Unlock()
		return p, errNoAgent
	}
	able, run, web := !a.toolless[in.Model], a.mayRun(in), a.mayOpen(in)
	a.mu.Unlock()
	sys, err := a.system(id, "", able)
	if err != nil {
		return p, err
	}
	hist, err := a.messages(id)
	if err != nil {
		return p, err
	}
	_, _, note := a.recall(id, hist)
	p.Text = withSummary(sys, note)
	if able {
		var ts []struct {
			Function struct{ Name, Description string }
		}
		if err := json.Unmarshal(toolList(run, web), &ts); err != nil {
			return p, err
		}
		for _, t := range ts {
			p.Tools = append(p.Tools, Tool{t.Function.Name, t.Function.Description})
		}
	}
	return p, nil
}

func withSummary(sys, note string) string {
	if note == "" {
		return sys
	}
	return sys + "\n\nThe earlier part of this conversation, as a summary:\n" + note
}
