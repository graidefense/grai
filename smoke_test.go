package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSmoke runs the finished program on whatever system this is, from its
// commands to the files it leaves. The model is a stand-in.
func TestSmoke(t *testing.T) {
	bin := os.Getenv("GRAI_BIN")
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "grai"+exe)
		if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".").CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[{"id":"test"}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var q struct{ Messages []ChatMsg }
		json.Unmarshal(b, &q)
		delta := `{"content":"Noted, bärig."}`
		if q.Messages[len(q.Messages)-1].Role == "user" {
			delta = `{"tool_calls":[{"index":0,"id":"c","function":{"name":"remember","arguments":"{\"name\":\"garden:peas\",\"value\":\"früh\"}"}}]}`
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", delta)
	}))
	defer model.Close()
	home := t.TempDir()
	env := append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home+"/config", "XDG_DATA_HOME="+home+"/data", "XDG_STATE_HOME="+home+"/state",
		"XDG_CACHE_HOME="+home+"/cache", "XDG_RUNTIME_DIR="+home, "HF_HUB_CACHE="+home+"/hf", "OLLAMA_MODELS="+home+"/ollama", "LOCALAPPDATA="+filepath.Join(home, "local"),
		"PATH="+strings.Join([]string{filepath.Join(home, ".local", "bin"), filepath.Join(home, "local", "Programs", "grai"), os.Getenv("PATH")}, string(os.PathListSeparator)))
	os.MkdirAll(home+"/config/grai", 0o755)
	os.WriteFile(home+"/config/grai/config.json", []byte(`{"name":"Joe","quiet":true,"server":"`+model.URL+`"}`), 0o644)
	grai := func(want string, args ...string) {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Env = env
		out := make(chan string, 1)
		go func() { b, _ := c.CombinedOutput(); out <- string(b) }()
		select {
		case s := <-out:
			if !strings.Contains(s, want) {
				t.Fatalf("grai %s: no %q in:\n%s", strings.Join(args, " "), want, s)
			}
		case <-time.After(60 * time.Second):
			c.Process.Kill()
			t.Fatalf("grai %s doesn't end", strings.Join(args, " "))
		}
	}
	defer func() {
		c := exec.Command(bin, "stop")
		c.Env = env
		c.Run()
		time.Sleep(500 * time.Millisecond) // Windows can't delete files that are open
	}()
	grai("Installed grai "+version, "install")
	grai("Installed grai "+version, "install") // over the old one
	grai("", "start")
	grai("is ready", "new", "alan")
	grai("Alan", "agents")
	grai("Noted, bärig.", "say", "I like early peas.")
	file := filepath.Join(home, "zwei Wörter.csv")
	os.WriteFile(file, []byte("a,1\n"), 0o644)
	grai(".csv", "give", "alan", file)
	grai("Backed up", "backup", "alan")
	grai("alan", "backups")
	folder := filepath.Join(home, "stick")
	os.MkdirAll(folder, 0o755)
	grai("", "folder", folder)
	time.Sleep(3 * time.Second) // the next look at the drives
	grai("now lives", "move", "alan", "stick")
	grai("bert", "copy", "alan", "computer", "bert")
	grai("Alan", "agents")
	grai("", "stop")
	b, err := os.ReadFile(filepath.Join(folder, "agents/alan/mem/memory.txt"))
	if err != nil || !strings.Contains(string(b), "- peas: früh") {
		t.Fatal(string(b), err)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "agents/alan/history.txt")); !strings.Contains(string(b), "Joe: I like early peas.") {
		t.Fatal(string(b))
	}
	if exists(filepath.Join(home, "data/grai/agents/alan/cfg")) {
		t.Error("left the agent behind")
	}
	t.Log("ok on", runtime.GOOS, runtime.GOARCH)
}
