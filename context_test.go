package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestCompacting(t *testing.T) {
	m := &model{}
	a, _, id, dir := one(t, m, "")
	a.cfg.Context = 6000
	h := "# max 64 KB\n"
	for i := range 40 {
		h += fmt.Sprintf("[2026-12-01 10:%02d] anna: Question %d. %s\n[2026-12-01 10:%02d] maxfield: Answer %d.\n", i, i, strings.Repeat("Some more words here. ", 15), i, i)
	}
	os.WriteFile(dir+"/history.txt", []byte(h), 0o644)
	summaries, saw := 0, ""
	m.reply = func(sys, u string) string {
		if strings.HasPrefix(sys, "You shorten") {
			summaries++
			if summaries == 1 && !strings.Contains(u, "Question 0.") || summaries == 2 && !strings.Contains(u, "They spoke about SUMMARY.") {
				t.Error("a part is missing:", clip(u, 400))
			}
			return "They spoke about SUMMARY."
		}
		saw = sys
		return "Fine."
	}
	u, err := a.usage(id)
	if err != nil || u.Left == 0 || u.Size != 6000 || u.Compacted != 0 {
		t.Fatalf("%+v %v", u, err)
	}
	a.Turn(context.Background(), id, "Go on.", "")
	parts := summaries
	if parts < 1 || parts > 3 || !strings.Contains(saw, "They spoke about SUMMARY.") {
		t.Fatal(summaries, clip(saw, 300))
	}
	if s := read(t, dir, "history.txt"); !strings.Contains(s, "Question 0.") || strings.Contains(s, "SUMMARY") || !strings.Contains(s, "Go on.") {
		t.Error("the history changed")
	}
	if u, _ := a.usage(id); u.Left != 0 || u.Compacted == 0 || u.Messages+u.Compacted != 82 || u.Summary == "" || u.Instructions+u.Memory+u.Conversation > u.Size-u.Answer {
		t.Errorf("%+v", u)
	}
	a.Turn(context.Background(), id, "And on.", "")
	if summaries != parts {
		t.Error("summarised again without need")
	}
	// Asked again from far back, the summary would know the future.
	ls, _ := a.messages(id)
	if err := a.exchange(context.Background(), id, "Question 2, but different", "", len(ls)-4); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saw, "SUMMARY") || a.briefs[id] != nil {
		t.Error("kept a summary of what never happened")
	}
	// On request, and never for almost nothing.
	if err := a.compactNow(id); err != nil || a.briefs[id] == nil {
		t.Error(err)
	}
	if err := a.compactNow(id); err == nil {
		t.Error("compacted nothing")
	}
	a.clear(id)
	if a.briefs[id] != nil {
		t.Error("an emptied conversation still has a summary")
	}
	// A model that can't summarise doesn't stop the conversation.
	os.WriteFile(dir+"/history.txt", []byte(h), 0o644)
	m.reply = func(sys, u string) string {
		if strings.HasPrefix(sys, "You shorten") {
			return ""
		}
		return "Still here."
	}
	a.Turn(context.Background(), id, "Hello?", "")
	if !strings.Contains(read(t, dir, "history.txt"), "Still here.") {
		t.Error("no answer")
	}
	// Measured numbers correct the estimate.
	a.measured(id, "x", []ChatMsg{{Content: strings.Repeat("a", 3000)}}, 0, 504, 10)
	if r := a.ratio["x"]; r < 0.49 || r > 0.51 || a.roomFor("x", 16000, 0) < 23000 {
		t.Error(r, a.roomFor("x", 16000, 0))
	}
}
