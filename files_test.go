package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func give(t *testing.T, a *App, id, name, body string) {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/upload", strings.NewReader(body))
	r.Header.Set("X-Agent", id)
	r.Header.Set("X-File", name)
	w := httptest.NewRecorder()
	(&server{app: a}).upload(w, r)
	if w.Code != 200 {
		t.Fatal(name, w.Body)
	}
}

// What the user reported: a file was added and sent, the agent said that it
// would read it, and stopped.
func TestReadsAGivenFile(t *testing.T) {
	var asked []string
	m := &model{}
	a, _, id, dir := one(t, m, "")
	m.reply = func(sys, u string) string {
		asked = append(asked, u)
		switch len(asked) {
		case 1:
			if !strings.Contains(sys, "tactics.txt (") || !strings.Contains(sys, "read_file") {
				t.Error("not told about the file:", sys)
			}
			return "I see that there is a file named `tactics.txt` in the `/work` directory. I have not processed it yet. I will now read it to understand the contents of FM 3-90: TACTICS."
		case 2:
			return `{{read_file {"file":"/work/tactics.txt"}}}`
		case 3:
			return `{{write_file {"file":"tactics-notes.txt","text":"one"}}} {{read_file {"file":"tactics.txt","part":2}}}`
		case 4:
			return `{{write_file {"file":"tactics-notes.txt","text":"two","add":"yes"}}} {{read_file {"file":"tactics.txt","part":"99"}}}`
		}
		return "It is about tactics."
	}
	give(t, a, id, "tactics.txt", strings.Repeat("Attack from the march.\n", 1000))
	give(t, a, id, "tc-real.jpg", "\xff\xd8\xff\x00\x00")
	if v := a.view().Agents[0].Files; len(v) != 2 || !v[0].New || !v[1].New {
		t.Fatal(v)
	}
	text := "Look at this" + a.attach(id)
	if text != "Look at this\n\n[Files: tactics.txt (23 KB), tc-real.jpg (1 KB)]" {
		t.Errorf("%q", text)
	}
	if s := a.attach(id); s != "" || a.view().Agents[0].Files[0].New {
		t.Error("sent twice:", s)
	}
	if err := a.Turn(context.Background(), id, text, ""); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 5 || asked[1] != nudge || !strings.Contains(asked[2], "part 1 of 3") || !strings.Contains(asked[2], "part 2.") || !strings.Contains(asked[3], "part 2 of 3") || !strings.Contains(asked[4], "only 3 parts") {
		for _, x := range asked {
			t.Log(len(x), clip(x, 100), x[max(0, len(x)-250):])
		}
		t.Error(len(asked))
	}
	if s := read(t, dir, "mem/tactics-notes.txt"); s != "one\ntwo\n" {
		t.Errorf("%q", s)
	}
	h := read(t, dir, "history.txt")
	if !strings.Contains(h, "[Files: tactics.txt (23 KB)") || !strings.Contains(h, "It is about tactics.") || strings.Contains(h, "didn't call a tool") {
		t.Error(h)
	}
	if s := a.recent(id); !strings.Contains(s, "Read tactics.txt, part 2") {
		t.Error(s)
	}
	for _, f := range []string{"/work/../../state.json", "/work/.part-x", "/work/tc-real.jpg"} {
		if s := a.readPart(id, strings.TrimPrefix(f, "/work/"), ""); strings.HasPrefix(s, workMark) {
			t.Error(f, s)
		}
	}
	if s := givenText(id, false); !strings.Contains(s, "Attack from the march.") || !strings.Contains(s, "can't read this kind") || len(s) > 5000 {
		t.Error(len(s), clip(s, 300))
	}
}

func TestAnnounces(t *testing.T) {
	for s, want := range map[string]bool{
		"I will now read it to understand the contents of FM 3-90: TACTICS.": true,
		"Good point.\n\nLet me check the file.":                              true,
		"I'll look at the first part and make notes:":                        true,
		"Ich lese jetzt die Datei.":                                          true,
		"Let me know if I should read it.":                                   false,
		"If you like, I will read the next part.":                            false,
		"I will read the rest now?":                                          false,
		"The file has 12 lines.":                                             false,
		"I read it. It is about tactics.":                                    false,
		"I will now read it.\n\nDone: it has 12 lines.":                      false,
		"Ich bin jetzt fertig.":                                              false,
	} {
		if announces(s) != want {
			t.Error(s)
		}
	}
	n := 0
	a, _, id, _ := one(t, &model{reply: func(_, _ string) string { n++; return fmt.Sprint("I will read it now. ", n) }}, "")
	a.Turn(context.Background(), id, "Read it", "")
	if n > 4 { // the answer, two reminders, and at most one look back
		t.Error("asked", n, "times")
	}
}
