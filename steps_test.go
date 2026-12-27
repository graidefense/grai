package main

import (
	"context"
	"strings"
	"testing"
)

func TestSteps(t *testing.T) {
	if why := sandbox(); why != "" {
		t.Skip(why)
	}
	m := &model{}
	a, _, id, dir := one(t, m, "")
	a.setRun(id, true)
	events := a.subscribe()
	defer a.unsubscribe(events)
	n := 0
	m.reply = func(sys, u string) string {
		switch n++; n {
		case 1:
			if !strings.Contains(sys, "How to work") {
				t.Error("no advice on how to work")
			}
			return `I look first.{{run_command {"command":"ls nothing"}}}`
		case 2:
			return `{{run_command {"command":"echo right"}}}`
		}
		return "Done."
	}
	a.Turn(context.Background(), id, "Do it.", "")
	var got []string
	for len(events) > 0 {
		if e := <-events; e.Type == "step" {
			got = append(got, e.Step.What+" "+e.Step.State)
		}
	}
	if s := strings.Join(got, ", "); s != "ls nothing running, ls nothing failed, echo right running, echo right done" {
		t.Error(s)
	}
	if s := read(t, dir, "history.txt"); !strings.Contains(s, "I look first.") || strings.Contains(s, "echo right") {
		t.Error(s)
	}
	// The next message still knows what was done.
	if s, _ := a.system(id, "", true); !strings.Contains(s, "echo right\n  done: right") {
		t.Error(clip(s, 200))
	}
	a.clear(id)
	if s := a.recent(id); s != "" {
		t.Error("remembers steps of an emptied conversation:", s)
	}
	// Going in circles ends, and so does work without end.
	n, runs := 0, 0
	m.reply = func(sys, u string) string {
		if n++; strings.HasPrefix(u, "Not run") {
			return "I give up."
		}
		runs++
		return `{{run_command {"command":"echo again"}}}`
	}
	a.Turn(context.Background(), id, "Loop.", "")
	if runs != 3 || !strings.Contains(read(t, dir, "history.txt"), "I give up.") {
		t.Error("circles:", runs)
	}
}
