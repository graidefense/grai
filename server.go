package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed ui.html
var page []byte

// Runtime tells other grai commands how to reach the running one. The file
// is readable by its user only.
type Runtime struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

func runtimeFile() string {
	d := os.Getenv("XDG_RUNTIME_DIR")
	if d == "" {
		d = stateDir()
	}
	return filepath.Join(d, "grai.json")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
func mkdir(p string) error { return os.MkdirAll(p, 0o755) }
func bad(s string) error   { return errors.New(s) }

type server struct {
	app     *App
	token   string
	host    string
	mu      sync.Mutex
	tickets map[string]time.Time
	files   map[string][3]string // ticket: agent, file, and "kept" for one in mem/
}

// ticket lets the window sign in once. The address of a window can be seen by
// other users of the computer, so it never holds the token itself.
func (s *server) ticket() string {
	t := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.tickets {
		if time.Since(v) > time.Minute {
			delete(s.tickets, k)
		}
	}
	s.tickets[t] = time.Now()
	return t
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Write(page)
	})
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Ticket string }
		json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&b)
		s.mu.Lock()
		at, ok := s.tickets[b.Ticket]
		delete(s.tickets, b.Ticket)
		s.mu.Unlock()
		if !ok || time.Since(at) > time.Minute {
			fail(w, 403, bad("this window's link has expired. Open it again with: grai window"))
			return
		}
		reply(w, map[string]string{"token": s.token})
	})
	mux.HandleFunc("GET /file/{ticket}", s.download)
	mux.Handle("/api/", s.auth(s.api()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only answer to our own address, so that no website can reach us
		// through a name that points to this computer.
		if r.Host != s.host {
			http.Error(w, "wrong host", 421)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func (s *server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) != 1 {
			fail(w, 401, bad("not signed in"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// Request is the body of every POST.
type Request struct {
	Agent  string            `json:"agent"`
	Text   string            `json:"text"`
	Name   string            `json:"name"`
	Drive  string            `json:"drive"`
	Before string            `json:"before"`
	ID     string            `json:"id"`
	Yes    bool              `json:"yes"`
	N      int               `json:"n"`
	Env    map[string]string `json:"env,omitempty"`
}

// View is everything an interface needs to draw itself.
type View struct {
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Agents   []AgentInfo       `json:"agents"`
	Drives   []Drive           `json:"drives"`
	Models   []Model           `json:"models"`
	Suggest  []Suggestion      `json:"suggest"`
	Default  string            `json:"default"` // the model used without an agent
	GPUs     []GPU             `json:"gpus"`
	Engine   bool              `json:"engine"`
	Engines  []string          `json:"engines"` // the kinds there are for this system
	Ollama   bool              `json:"ollama"`  // Ollama is running and can run its own models
	OnCPU    bool              `json:"on_cpu"`
	Pending  []Pending         `json:"pending"`
	Opening  []*Opening        `json:"opening"`
	Jobs     []Event           `json:"jobs"`
	Last     string            `json:"last"`
	Remote   string            `json:"remote,omitempty"` // server that conversations are sent to
	Thinking bool              `json:"thinking"`
	Context  int               `json:"context"`
	Running  []string          `json:"running"`
	Queued   map[string]string `json:"queued"`
}

func (a *App) view() View {
	engine := engineBin() != ""
	a.mu.Lock()
	defer a.mu.Unlock()
	v := View{Name: a.cfg.Name, Version: version, Models: a.models, GPUs: a.gpus, Engine: engine, Ollama: a.ollamaUp,
		Engines: variants, Suggest: suggestions(a.gpus), Pending: a.pending, Thinking: a.cfg.Thinking, Context: a.cfg.size(),
		Agents: []AgentInfo{}, Drives: []Drive{}, Jobs: []Event{}, Running: []string{}, Queued: map[string]string{}}
	v.OnCPU = a.engine.onCPU
	// Empty lists, not null: the window counts on them.
	if v.Models == nil {
		v.Models = []Model{}
	}
	if v.GPUs == nil {
		v.GPUs = []GPU{}
	}
	v.Opening = append([]*Opening{}, a.opening...)
	if v.Pending == nil {
		v.Pending = []Pending{}
	}
	v.Default, _ = a.chooseModel(nil)
	if a.cfg.Server != "" && remote(a.cfg.Server) {
		v.Remote = a.cfg.Server
	}
	for _, id := range a.order {
		d, ok := a.drives[id]
		if !ok {
			continue
		}
		d.Saves = a.st.Saves[d.key()]
		v.Drives = append(v.Drives, d)
		var here []AgentInfo
		for _, in := range a.agents {
			if in.Drive == id {
				c := *in
				c.Files, c.Reads = workFiles(c.ID), []string{}
				for i := range c.Files {
					c.Files[i].New = a.fresh[id2(c.ID, c.Files[i].Name)]
				}
				c.Web, c.Sites = a.mayOpen(in), append([]string{}, a.st.Access[in.key].Sites...)
				c.Runs, c.Everyone = a.mayRun(in), a.st.Access[in.key].Everyone
				for _, x := range a.agents {
					if a.mayRead(in, x) {
						c.Reads = append(c.Reads, x.ID)
					}
				}
				here = append(here, c)
				if in.key == a.st.Last {
					v.Last = in.ID
				}
			}
		}
		slices.SortFunc(here, func(x, y AgentInfo) int { return strings.Compare(x.Name, y.Name) })
		v.Agents = append(v.Agents, here...)
	}
	v.Drives = append(v.Drives, a.blanks...)
	for _, j := range a.jobs {
		v.Jobs = append(v.Jobs, j)
	}
	for id, text := range a.queued {
		v.Queued[id] = text
	}
	for id := range a.running {
		v.Running = append(v.Running, id)
	}
	return v
}

func (s *server) api() http.Handler {
	a := s.app
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.view()) })
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /api/upload", s.upload)
	post := func(path string, f func(Request) (any, error)) {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			var q Request
			if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&q); err != nil {
				fail(w, 400, err)
				return
			}
			v, err := f(q)
			if err != nil {
				fail(w, 409, err)
				return
			}
			if v == nil {
				v = struct{}{}
			}
			reply(w, v)
		})
	}
	post("messages", func(q Request) (any, error) {
		type msg struct {
			Time string `json:"time"`
			Name string `json:"name"`
			Text string `json:"text"`
			Mine bool   `json:"mine"` // written by a person
		}
		ls, err := a.messages(q.Agent)
		if err != nil {
			return nil, err
		}
		_, name, _ := strings.Cut(q.Agent, "/")
		if name == "" {
			name = "assistant"
		}
		out := []msg{}
		for _, l := range ls {
			out = append(out, msg{l.Time.Format("2006-01-02 15:04"), l.Name, l.Text, !strings.EqualFold(l.Name, name)})
		}
		a.mu.Lock()
		if in := a.agents[q.Agent]; in != nil && a.st.Last != in.key {
			a.st.Last = in.key
			a.st.save()
		}
		a.mu.Unlock()
		return out, nil
	})
	post("chat", func(q Request) (any, error) {
		text := strings.TrimSpace(strings.TrimSpace(q.Text) + a.attach(q.Agent))
		if text == "" {
			return nil, bad("write something first")
		}
		a.Say(q.Agent, text)
		return nil, nil
	})
	// Stopping gives a waiting message back instead of sending it.
	post("stop", func(q Request) (any, error) {
		text := a.takeQueued(q.Agent)
		a.stop(q.Agent)
		return text, nil
	})
	post("unqueue", func(q Request) (any, error) { return a.takeQueued(q.Agent), nil })
	post("now", func(q Request) (any, error) { a.stop(q.Agent); return nil, nil }) // what waits goes next
	post("again", func(q Request) (any, error) {
		if strings.TrimSpace(q.Text) == "" {
			return nil, bad("write something first")
		}
		return nil, a.Again(q.Agent, q.Before, strings.TrimSpace(q.Text), q.N)
	})
	post("clear", func(q Request) (any, error) { return nil, a.clear(q.Agent) })
	post("allow", func(q Request) (any, error) { return nil, a.allow(q.Agent, q.Yes) })
	post("tasks", func(q Request) (any, error) { return nil, a.allowTasks(q.Agent, q.Yes) })
	post("undo", func(q Request) (any, error) { return nil, a.undo(q.ID) })
	post("send", func(q Request) (any, error) { return nil, a.settle(q.ID, q.Agent) })
	post("model", func(q Request) (any, error) { return nil, a.setModel(q.Agent, q.Name) })
	post("prefer", func(q Request) (any, error) { return nil, a.preferModel(q.Agent) })
	post("read", func(q Request) (any, error) { return a.readFile(q.Agent, q.Name) })
	post("write", func(q Request) (any, error) { return nil, a.writeFile(q.Agent, q.Name, q.Before, q.Text) })
	post("folder", func(q Request) (any, error) { return nil, a.addFolder(q.Text) })
	post("new", func(q Request) (any, error) { return a.create(q.Drive, q.Name, q.Text) })
	post("copy", func(q Request) (any, error) { return a.copyAgent(q.Agent, q.Drive, q.Name, false) })
	post("move", func(q Request) (any, error) { return a.copyAgent(q.Agent, q.Drive, q.Name, true) })
	post("backup", func(q Request) (any, error) { return a.backup(q.Agent, q.Drive) })
	post("backups", func(q Request) (any, error) { return a.backups(), nil })
	post("restore", func(q Request) (any, error) { return a.restore(q.Name, q.ID, q.Drive, q.Yes) })
	post("remove", func(q Request) (any, error) { return nil, a.remove(q.Agent, q.Yes) })
	post("access", func(q Request) (any, error) { return a.accessView(), nil })
	post("file", func(q Request) (any, error) {
		t := rand.Text()
		s.mu.Lock()
		s.files[t] = [3]string{q.Agent, q.Name, q.Text}
		s.mu.Unlock()
		return "/file/" + t, nil
	})
	post("kept", func(q Request) (any, error) { return a.kept(q.Agent) })
	post("remove-kept", func(q Request) (any, error) { return nil, a.removeKept(q.Agent, q.Name) })
	post("remove-file", func(q Request) (any, error) { return nil, a.removeFile(q.Agent, q.Name) })
	post("prompt", func(q Request) (any, error) { return a.prompt(q.Agent) })
	post("usage", func(q Request) (any, error) { return a.usage(q.Agent) })
	post("compact", func(q Request) (any, error) { return nil, a.compactNow(q.Agent) })
	post("steps", func(q Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		out := []Step{}
		for _, s := range a.steps[q.Agent] {
			if t, ok := a.since[q.Agent]; ok && !s.at.Before(t) {
				out = append(out, *s)
			}
		}
		return out, nil
	})
	post("web", func(q Request) (any, error) { return nil, a.setWeb(q.Agent, q.Yes) })
	post("open", func(q Request) (any, error) { return nil, a.answerOpening(q.ID, q.Text) })
	post("forget-site", func(q Request) (any, error) { return nil, a.forgetSite(q.Agent, q.Name) })
	post("run", func(q Request) (any, error) { return nil, a.setRun(q.Agent, q.Yes) })
	post("read-access", func(q Request) (any, error) { return a.setAccess(q.Agent, q.Text, q.Yes) })
	post("settings", func(q Request) (any, error) { return a.settings(), nil })
	post("configure", func(q Request) (any, error) { return nil, a.configure(q.Name, q.Text) })
	post("forget-agent", func(q Request) (any, error) { return nil, a.forgetAgent(q.Name) })
	post("get", func(q Request) (any, error) {
		return nil, a.job("model", "Downloading "+q.Name, func(p func(int64, int64)) (string, error) {
			return getModel(context.Background(), q.Name, p)
		})
	})
	post("engine", func(q Request) (any, error) {
		if q.Name != "" && !slices.Contains(variants, q.Name) {
			return nil, fmt.Errorf("choose one of: %s", strings.Join(variants, ", "))
		}
		return nil, a.job("engine", "Downloading the engine (llama.cpp)", func(p func(int64, int64)) (string, error) {
			return getEngine(context.Background(), q.Name, p, a.engine.Stop)
		})
	})
	post("reload", func(q Request) (any, error) { a.reloadModels(); return nil, nil })
	post("window", func(q Request) (any, error) {
		a.win.setEnv(q.Env)
		how, err := a.win.toggle()
		return how, err
	})
	post("link", func(q Request) (any, error) { return nil, a.win.link(q.Name) })
	post("quit", func(q Request) (any, error) {
		go func() { time.Sleep(100 * time.Millisecond); quitOnce.Do(func() { close(quit) }) }()
		return nil, nil
	})
	return mux
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	c := s.app.subscribe()
	defer s.app.unsubscribe(c)
	w.Header().Set("Content-Type", "text/event-stream")
	fl := http.NewResponseController(w)
	io.WriteString(w, "data: {\"type\":\"state\"}\n\n")
	fl.Flush()
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			io.WriteString(w, ": still here\n\n")
		case e, ok := <-c:
			if !ok {
				return
			}
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
			for more := true; more; { // send what has gathered in one go
				select {
				case e, ok := <-c:
					if !ok {
						return
					}
					b, _ := json.Marshal(e)
					fmt.Fprintf(w, "data: %s\n\n", b)
				default:
					more = false
				}
			}
		}
		if fl.Flush() != nil {
			return
		}
	}
}

// quit ends the background process.
var (
	quit     = make(chan struct{})
	quitOnce sync.Once
)

// serve is the background process. There is one for each user.
func serve() error {
	lock, err := os.OpenFile(runtimeFile()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if !lockAlone(lock) {
		return bad("grai is already running")
	}
	app, err := newApp()
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", "127.0.0.1:4724") // GRAI on a telephone keypad
	if err != nil {
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	s := &server{app: app, token: rand.Text() + rand.Text(), host: l.Addr().String(), tickets: map[string]time.Time{}, files: map[string][3]string{}}
	app.win = window{url: func() string { return "http://" + s.host + "/#" + s.ticket() }}
	app.win.setEnv(desktopEnv())
	os.Remove(runtimeFile())
	if err := saveJSON(runtimeFile(), Runtime{"http://" + s.host, s.token, os.Getpid(), version}); err != nil {
		return err
	}
	defer os.Remove(runtimeFile())
	wipe(filesDir()) // left over if grai was stopped the hard way
	defer wipe(filesDir())
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	refreshIcon()
	go app.reloadModels()
	go app.watch(ctx)
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
	select {
	case <-ctx.Done():
	case <-quit:
		cancel()
	}
	srv.Close()
	app.win.close()
	app.engine.Stop()
	app.leaveOllama("", true)
	return nil
}
