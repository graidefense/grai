package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestKeep(t *testing.T) {
	a, _, id, dirs := crew(t, &model{}, "alan", "carl")
	alan, carl := id["alan"], id["carl"]
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + strings.Repeat("\xff\x00", 200)
	do := func(who, tool, args string) string {
		t.Helper()
		var c ToolCall
		c.Func.Name, c.Func.Args = tool, args
		s, _ := a.act(context.Background(), who, c)
		return s
	}
	undoLast := func() {
		t.Helper()
		if len(a.undos) != 1 {
			t.Fatal("undo steps:", len(a.undos))
		}
		for k := range a.undos {
			if err := a.undo(k); err != nil {
				t.Fatal(err)
			}
		}
	}
	a.addFile(alan, "plan.png", -1, strings.NewReader(png))
	a.addFile(alan, "keys.txt", -1, strings.NewReader("password: hunter2"))
	if s := do(alan, "save_file", `{"file":"/work/plan.png","to":"garden/plan.png"}`); !strings.HasPrefix(s, "Saved") {
		t.Fatal(s)
	}
	if read(t, dirs["alan"], "mem/garden/plan.png") != png {
		t.Fatal("the copy differs")
	}
	undoLast()
	if _, err := os.Stat(dirs["alan"] + "/mem/garden"); err == nil {
		t.Error("undo left a folder")
	}
	do(alan, "save_file", `{"file":"plan.png","to":"garden/plan.png"}`)
	clear(a.undos)
	if s := do(alan, "write_file", `{"file":"garden/plan.png","text":"oops"}`); !strings.Contains(s, "Not done") || read(t, dirs["alan"], "mem/garden/plan.png") != png {
		t.Error("a text replaced a picture:", s)
	}
	do(alan, "write_file", `{"file":"garden/beds.csv","text":"bed,crop\nsouth,peas"}`)
	clear(a.undos)
	if s := do(alan, "read_file", `{"file":"garden/beds.csv"}`); !strings.HasPrefix(s, "bed,crop") {
		t.Error(s)
	}
	if s := do(alan, "read_file", `{"file":"garden/plan.png"}`); !strings.Contains(s, "not a text file") {
		t.Error(s)
	}
	for args, want := range map[string]string{
		`{"file":"keys.txt"}`:                         "password",
		`{"file":"../../keep_test.go"}`:               "no file",
		`{"file":"plan.png","to":"../cfg/x.png"}`:     "can't be used",
		`{"file":"plan.png","to":"memory.txt"}`:       "remember",
		`{"file":"plan.png","to":"carl/plan.png"}`:    "another agent",
		`{"file":"plan.png","to":"a/b/c/d/e.png"}`:    "can't be used",
		`{"file":"plan.png","to":".hidden/plan.png"}`: "can't be used",
	} {
		if s := do(alan, "save_file", args); !strings.Contains(s, want) {
			t.Error(args, s)
		}
	}
	if s := do(alan, "write_file", `{"file":"carl/note.txt","text":"x"}`); !strings.Contains(s, "message") {
		t.Error("wrote for Carl:", s)
	}

	// Carl sees Alan's files, in any form, once he may read them.
	if s := do(carl, "read_file", `{"file":"alan/garden/beds.csv"}`); strings.Contains(s, "peas") {
		t.Error("read without permission")
	}
	a.setAccess(carl, alan, true)
	if sys, _ := a.system(carl, "", true); !strings.Contains(sys, "alan: memory.txt, garden/beds.csv (") || !strings.Contains(sys, "garden/plan.png (") || !strings.Contains(sys, "leave a message: Alan.") {
		t.Error(sys)
	}
	if s := do(carl, "read_file", `{"file":"alan/garden/beds.csv"}`); !strings.Contains(s, "south,peas") {
		t.Error(s)
	}
	if s := do(carl, "read_file", `{"file":"Alan/garden/plan.png"}`); !strings.Contains(s, "not a text file") {
		t.Error(s)
	}
	if sandbox() == "" {
		a.setRun(carl, true)
		if out, err := a.run(context.Background(), carl, "wc -c < /others/alan/garden/plan.png"); err != nil || strings.TrimSpace(out) != strconv.Itoa(len(png)) {
			t.Error(out, err, len(png))
		}
	}
	if s := do(carl, "delete_file", `{"file":"alan/garden/beds.csv"}`); !strings.Contains(s, "no such file") {
		t.Error(s)
	}

	// A message for somebody who isn't here stays the agent's task.
	if s := do(alan, "send_message", `{"to":"Greta","text":"Hello"}`); !strings.Contains(s, "task") || len(a.pending) != 0 {
		t.Error(s)
	}

	do(alan, "delete_file", `{"file":"garden/plan.png"}`)
	if a.hasFile(alan, "garden/plan.png") {
		t.Error("not deleted")
	}
	undoLast()
	if read(t, dirs["alan"], "mem/garden/plan.png") != png {
		t.Error("undo lost the picture")
	}

	// The window: list, add, fetch and delete.
	s := &server{app: a, token: "k", files: map[string][3]string{}}
	send := func(name, body string) int {
		r := httptest.NewRequest("POST", "/api/upload", strings.NewReader(body))
		r.Header.Set("X-Agent", alan)
		r.Header.Set("X-File", name)
		r.Header.Set("X-Keep", "1")
		w := httptest.NewRecorder()
		s.upload(w, r)
		return w.Code
	}
	if send("Sales%202026.xlsx", png) != 200 || send("Sales%202026.xlsx", "x") == 200 || send("memory.txt", "x") == 200 {
		t.Error("upload")
	}
	fs, _ := a.kept(alan)
	if len(fs) != 3 || fs[0].Name != "Sales 2026.xlsx" || fs[2].Name != "garden/plan.png" {
		t.Error(fs)
	}
	s.files["t"] = [3]string{alan, "garden/plan.png", "kept"}
	r := httptest.NewRequest("GET", "/file/t", nil)
	r.SetPathValue("ticket", "t")
	w := httptest.NewRecorder()
	s.download(w, r)
	if b, _ := io.ReadAll(w.Body); w.Code != http.StatusOK || !bytes.Equal(b, []byte(png)) || !strings.Contains(w.Header().Get("Content-Disposition"), "''plan.png") {
		t.Error(w.Code, w.Header())
	}
	if a.removeKept(alan, "memory.txt") == nil || a.removeKept(alan, "garden/plan.png") != nil || a.hasFile(alan, "garden/plan.png") {
		t.Error("delete")
	}
}

// Remembering something in the middle of a task doesn't end it.
func TestRememberInTheMiddle(t *testing.T) {
	n := 0
	a, _, id, dir := one(t, &model{reply: func(_, _ string) string {
		n++
		return []string{`First I look. {{read_file {"file":"memory.txt"}}}`, `{{remember {"name":"plan","value":"garden/plan.png"}}}`, "All done."}[min(n, 3)-1]
	}}, "")
	if err := a.Turn(context.Background(), id, "Keep the plan", ""); err != nil {
		t.Fatal(err)
	}
	if h := read(t, dir, "history.txt"); !strings.Contains(h, "All done.") {
		t.Error(n, h)
	}
}
