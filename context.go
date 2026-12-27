package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"graidefense.com/grai/geist"
)

// The context is everything that a model reads at once: instructions, memory,
// conversation, tools and its own answer. How many tokens a text has is known
// only to the model. grai estimates it, and corrects the estimate with what
// the engine reports after each answer.

const usualContext = 16384

// Usage says how full an agent's context would be with the next message.
type Usage struct {
	Size         int  `json:"size"`         // the whole context
	Max          int  `json:"max"`          // the most this model can take, if known
	Instructions int  `json:"instructions"` // with the tools and permissions
	Memory       int  `json:"memory"`
	Conversation int  `json:"conversation"`
	Answer       int  `json:"answer"`   // kept free for the answer
	Messages     int  `json:"messages"` // those that fit
	Left         int  `json:"left"`     // older ones that don't
	Last         int  `json:"last"`     // what the last exchange took at most, with its tools
	Measured     bool `json:"measured"`

	Summary   string `json:"summary"`   // stands for the messages before those
	Compacted int    `json:"compacted"` // how many it stands for
}

func (u Usage) text() string {
	used := u.Instructions + u.Memory + u.Conversation
	s := fmt.Sprintf("%d of %d tokens in use:\n  instructions and tools %7d\n  memory                 %7d\n  conversation           %7d\n  free                   %7d\n  kept for the answer    %7d\n",
		used, u.Size, u.Instructions, u.Memory, u.Conversation, max(0, u.Size-u.Answer-used), u.Answer)
	if u.Compacted > 0 {
		s += fmt.Sprintf("Older messages replaced by a summary: %d\n", u.Compacted)
	}
	if u.Max > 0 {
		s += fmt.Sprintf("This model can read up to %d.\n", u.Max)
	}
	return s
}

// size is what the user chose, or the usual.
func (c Config) size() int {
	if c.Context == 0 {
		return usualContext
	}
	return c.Context
}

// roomFor returns how much estimated text a model can take besides its tools
// and its answer. The caller holds a.mu.
func (a *App) roomFor(model string, size int, tools int) int {
	limit := size * 3 / 4
	if r := a.ratio[model]; r > 0 {
		limit = int(float64(limit) / r)
	}
	return limit - min(tools, limit/4)
}

// measured compares an estimate with what the engine counted.
func (a *App) measured(id, model string, msgs []ChatMsg, tools int, prompt, answer int) {
	if prompt <= 0 {
		return
	}
	est := tools
	for _, m := range msgs {
		est += tokens(m.Content)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if est > 200 {
		a.ratio[model] = max(0.4, min(1.5, float64(prompt)/float64(est)))
	}
	if a.agents[id] != nil {
		a.peak[id] = max(a.peak[id], prompt+answer)
	}
}

func toolTokens(run, web bool) int { return tokens(string(toolList(run, web))) }

func (a *App) usage(id string) (Usage, error) {
	var u Usage
	a.mu.Lock()
	in := a.agents[id]
	if in == nil {
		a.mu.Unlock()
		return u, errNoAgent
	}
	model := in.Model
	u.Size = a.cfg.size()
	if s, ok := a.sizes[model]; ok && s.asked == u.Size { // what the engine really gave
		u.Size, u.Max = s.got, s.max
	}
	able := !a.toolless[model]
	tools := 0
	if able {
		tools = toolTokens(a.mayRun(in), a.mayOpen(in))
	}
	u.Last, u.Measured = a.peak[id], a.ratio[model] > 0
	r := a.ratio[model]
	if r == 0 {
		r = 1
	}
	limit := a.roomFor(model, u.Size, tools)
	a.mu.Unlock()
	sys, err := a.system(id, "", able)
	if err != nil {
		return u, err
	}
	mem := ""
	if err := a.with(id, func(_ AgentInfo, ag *geist.Agent) error { mem = ag.Memory(); return nil }); err != nil {
		return u, err
	}
	hist, err := a.messages(id)
	if err != nil {
		return u, err
	}
	old, hist, note := a.recall(id, hist)
	n, talk := fitting(hist, limit-tokens(sys)-tokens(note))
	if note != "" {
		talk += tokens(note)
	}
	u.Summary, u.Compacted = note, old
	real := func(est int) int { return int(float64(est) * r) }
	u.Memory = real(len(strings.TrimSpace(mem)) / 3)
	u.Instructions = max(0, real(tokens(sys)+tools)-u.Memory)
	u.Conversation, u.Messages, u.Left = real(talk), n, len(hist)-n
	u.Answer = u.Size / 4
	return u, nil
}

// fitting counts the newest messages that fit, and their tokens.
func fitting(hist []geist.Line, room int) (n, used int) {
	for i := len(hist); i > 0 && room-used > tokens(hist[i-1].Text); i-- {
		used += tokens(hist[i-1].Text)
		n++
	}
	return
}

type contextSize struct{ asked, got, max int }

// Compacting. When a conversation no longer fits, the older part is replaced
// by a summary that the model writes. Only what the model reads changes: the
// messages stay in history.txt. The summary is kept in memory and nowhere
// else, because it belongs to the conversation. In mem/ other agents could
// read it.

type brief struct {
	text string
	upto geist.Line // the last message that it covers
}

func sameLine(x, y geist.Line) bool {
	return x.Time.Equal(y.Time) && x.Name == y.Name && x.Text == y.Text
}

// recall splits the conversation into what a summary stands for, and the rest.
// A summary that no longer fits the conversation is forgotten.
func (a *App) recall(id string, hist []geist.Line) (covered int, rest []geist.Line, summary string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.briefs[id]
	if b == nil {
		return 0, hist, ""
	}
	for i := len(hist) - 1; i >= 0; i-- {
		if sameLine(hist[i], b.upto) {
			return i + 1, hist[i+1:], b.text
		}
	}
	if len(hist) > 0 && hist[0].Time.After(b.upto.Time) { // the covered part has left history.txt
		return 0, hist, b.text
	}
	delete(a.briefs, id) // the user went back to before the summary
	return 0, hist, ""
}

const summaryWords = 300

// compact writes a summary for all but the newest messages, which may take up
// to room tokens. It returns how many messages it stands for now.
func (a *App) compact(ctx context.Context, id string, be Backend, hist []geist.Line, room int) (int, error) {
	_, rest, before := a.recall(id, hist)
	keep, _ := fitting(rest, room)
	keep = max(keep, min(2, len(rest)))
	old := rest[:len(rest)-keep]
	if len(old) == 0 {
		return 0, errors.New("the conversation is short already")
	}
	a.emit(Event{Type: "status", Agent: id, Text: "Summarising the older part of the conversation"})
	text := geist.History{Lines: old}.String()
	_, text, _ = strings.Cut(text, "\n")
	_, name, _ := strings.Cut(id, "/")
	be.Tools, be.Run, be.Web, be.counted = false, false, false, nil
	// What is too long for the model to read at once is done in parts, each
	// with the summary so far.
	for _, part := range split(text, max(2000, be.Ctx*3/2-summaryWords*8)) {
		if before != "" {
			part = "Summary of what came before:\n" + before + "\n\nWhat followed:\n" + part
		}
		out := ""
		_, _, err := be.Chat(ctx, []ChatMsg{{Role: "system", Content: "You shorten conversations so that they can go on. You add nothing and answer nothing."},
			{Role: "user", Content: fmt.Sprintf("Below is the older part of a conversation between %s and the agent %s. Write a summary for %s in at most %d words. Keep what was asked and decided, facts, names and numbers, files, open questions and promises. Leave out greetings and what no longer matters. Write only the summary.\n\n%s", a.me(), name, name, summaryWords, part)}},
			false, func(d string) { out += d }, func() {})
		if err != nil {
			return 0, err
		}
		if before = clip(strings.TrimSpace(out), summaryWords*12); before == "" {
			return 0, errors.New("the model wrote no summary")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.agents[id] == nil {
		return 0, errNoAgent
	}
	a.briefs[id] = &brief{before, old[len(old)-1]}
	return len(old), nil
}

// compactNow does it because the user asked.
func (a *App) compactNow(id string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.mu.Lock()
	if a.agents[id] == nil {
		a.mu.Unlock()
		return errNoAgent
	}
	if a.running[id] != nil {
		a.mu.Unlock()
		return errors.New("wait for the answer, or stop it first")
	}
	a.running[id] = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.running, id)
		a.mu.Unlock()
		a.emit(Event{Type: "done", Agent: id})
		if next := a.takeQueued(id); next != "" {
			a.Say(id, next)
		}
	}()
	select {
	case a.turn <- struct{}{}:
	default:
		return errors.New("another agent is being answered. Try again in a moment")
	}
	defer func() { <-a.turn }()
	hist, err := a.messages(id)
	if err != nil {
		return err
	}
	be, _, err := a.backend(ctx, id)
	if err != nil {
		return err
	}
	n, err := a.compact(ctx, id, be, hist, 0)
	if err == nil {
		a.emit(Event{Type: "action", Agent: id, Text: summarised(n)})
	}
	return err
}

func summarised(n int) string {
	if n == 1 {
		return "Summarised an older message to make room"
	}
	return fmt.Sprintf("Summarised %d older messages to make room", n)
}
