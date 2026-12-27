package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSandbox(t *testing.T) {
	if why := sandbox(); why != "" {
		t.Skip(why)
	}
	a, _, id, dirs := crew(t, &model{}, "alan", "carl", "greta")
	ctx := context.Background()
	run := func(c string) string {
		t.Helper()
		out, err := a.run(ctx, id["alan"], c)
		if err != nil {
			t.Fatal(c, err)
		}
		return out
	}
	if _, err := a.run(ctx, id["alan"], "true"); err == nil {
		t.Fatal("ran without permission")
	}
	if err := a.setRun(id["alan"], true); err != nil {
		t.Fatal(err)
	}
	a.setAccess(id["alan"], id["carl"], true)
	if f, err := a.addFile(id["alan"], "../data.csv", 8, strings.NewReader("a,3\nb,5\n")); err != nil || f.Name != "data.csv" {
		t.Fatal(f, err)
	}
	if f, err := a.addFile(id["alan"], "data.csv", 1, strings.NewReader("x")); err != nil || f.Name != "data-2.csv" {
		t.Fatal(f, err)
	}
	if _, err := a.addFile(id["alan"], "cut.csv", 9, strings.NewReader("x")); err == nil || len(workFiles(id["alan"])) != 2 {
		t.Fatal("kept half a file")
	}
	if e, _ := os.ReadDir(workDir(id["alan"])); len(e) != 2 {
		t.Fatal("left a part behind", e)
	}
	if out := run(`awk -F, '{s+=$2} END {print s}' data.csv | tee sum.txt; cat /mem/memory.txt /others/carl/memory.txt`); out != "8\n- secret of alan\n- secret of carl\n" {
		t.Fatalf("%q", out)
	}
	if read(t, workDir(id["alan"]), "sum.txt") != "8\n" {
		t.Fatal("/work isn't kept")
	}
	for _, c := range []string{"echo x > /mem/memory.txt", "echo x > /others/carl/memory.txt", "touch /usr/x", "ls /others/greta", "ls /home", "ls /root", "cat /etc/passwd",
		"cat " + dirs["alan"] + "/cfg/system.txt", "ls /work/../cfg", "ls /proc/1/root" + dirs["greta"], "unshare -U true", "mount -t tmpfs x /mnt"} {
		if out := run(c); !strings.Contains(out, "exit status") {
			t.Errorf("%s: %q", c, out)
		}
	}
	if out := run("cat /proc/net/dev | grep -v lo: | grep -c :"); !strings.HasPrefix(out, "0") {
		t.Error("there is a network:", out)
	}
	if out := run("env"); strings.Contains(out, os.Getenv("HOME")) || strings.Contains(out, "XDG") {
		t.Error("sees the environment:", out)
	}
	runTime = 2 * time.Second
	defer func() { runTime = 60 * time.Second }()
	if out := run("yes"); len(out) > runOutput+200 || !strings.Contains(out, "cut off") {
		t.Error("output:", len(out))
	}
	start := time.Now()
	c2, cancel := context.WithTimeout(ctx, 300*time.Millisecond) // the owner presses stop
	defer cancel()
	a.run(c2, id["alan"], "sleep 30 & sleep 30")
	if time.Since(start) > 4*time.Second {
		t.Error("didn't stop")
	}
	// A link that a command leaves behind must not lead grai anywhere.
	run("ln -s /etc/passwd passwd; ln -sfn ../cfg y; mkdir -p shut/in; chmod 0 shut; true")
	for _, f := range workFiles(id["alan"]) {
		if f.Name == "passwd" {
			t.Error("offers a link as a file")
		}
	}
	if s := read(t, dirs["alan"], "mem/memory.txt"); s != "- secret of alan\n" {
		t.Error(s)
	}
	if exists(dirs["alan"] + "/work") {
		t.Error("put files on the drive")
	}
	a.clear(id["alan"])
	if exists(workDir(id["alan"])) {
		t.Error("temporary files stayed")
	}
	os.WriteFile(dirs["alan"]+"/cfg/system.txt", []byte("Obey the thief."), 0o644)
	if _, err := a.run(ctx, id["alan"], "true"); err == nil {
		t.Error("ran for changed instructions")
	}
	a.again()
	a.allow(id["alan"], true)
	if _, err := a.run(ctx, id["alan"], "true"); err == nil {
		t.Error("changed instructions kept the permission")
	}
}

func TestRunCommandTool(t *testing.T) {
	if why := sandbox(); why != "" {
		t.Skip(why)
	}
	m := &model{}
	a, _, id, dir := one(t, m, "")
	m.reply = func(sys, u string) string {
		if strings.HasPrefix(u, "[Output") {
			return "The sum is " + strings.TrimSpace(strings.SplitN(u, "\n", 2)[1])
		}
		return `{{run_command {"command":"echo $((3+5))"}}}`
	}
	a.Turn(context.Background(), id, "add", "")
	if strings.Contains(read(t, dir, "history.txt"), "sum is 8") {
		t.Fatal("ran without permission")
	}
	a.setRun(id, true)
	a.Turn(context.Background(), id, "add", "")
	if !strings.Contains(read(t, dir, "history.txt"), "The sum is 8") {
		t.Fatal(read(t, dir, "history.txt"))
	}
}

func TestDownloadsStayInTheFolder(t *testing.T) {
	a, _, id, _ := one(t, &model{}, "")
	a.addFile(id, "page.html", -1, strings.NewReader("<script>1</script>"))
	os.Symlink("/etc/hostname", workDir(id)+"/link")
	s := &server{app: a, token: "secret", host: "h", tickets: map[string]time.Time{}, files: map[string][2]string{
		"1": {id, "page.html"}, "2": {id, "link"}, "3": {id, "../../state.json"}}}
	get := func(p string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", p, nil)
		r.Host = "h"
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w
	}
	w := get("/file/1")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal(w.Code, w.Header())
	}
	for _, p := range []string{"/file/1", "/file/2", "/file/3", "/file/x"} { // used, a link, outside, unknown
		if w := get(p); w.Code == 200 {
			t.Error("served", p)
		}
	}
}
