package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The engine is llama-server from llama.cpp, run as a separate program. grai
// contains none of its code. It is either found on this computer or fetched
// from the llama.cpp project's own releases.

type GPU struct {
	Name string `json:"name"`
	MB   int    `json:"mb"`
}

type Engine struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	dead  chan struct{}
	log   *tail
	model string
	args  string
	url   string
	key   string
	ctx   int
	max   int // the longest context the model was made for
	tools bool
	onCPU bool
	seen  map[string]bool // agents whose text is in the engine's memory
}

func engineDir() string { return filepath.Join(dataDir(), "engine") }

func engineBin() string {
	if p := os.Getenv("GRAI_ENGINE"); p != "" {
		return p
	}
	p := filepath.Join(engineDir(), "llama-server"+exe)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	p, _ = exec.LookPath("llama-server")
	return p
}

var gpuRe = regexp.MustCompile(`^\s+\w+: (.+) \((\d+) MiB`)

// gpus asks the engine which graphics cards it can use.
func gpus() []GPU {
	bin := engineBin()
	if bin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, _ := engineCmd(ctx, bin, "--list-devices").CombinedOutput()
	return parseGPUs(string(b))
}

func parseGPUs(s string) (out []GPU) {
	for _, l := range strings.Split(s, "\n") {
		if m := gpuRe.FindStringSubmatch(l); m != nil {
			mb, _ := strconv.Atoi(m[2])
			out = append(out, GPU{m[1], mb})
		}
	}
	return
}

func engineCmd(ctx context.Context, bin string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, bin, args...)
	c.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(bin)+":"+os.Getenv("LD_LIBRARY_PATH"))
	child(c)
	return c
}

// tail keeps the last few KB of the engine's output, in memory only.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = append([]byte(nil), t.b[len(t.b)-8192:]...)
	}
	return len(p), nil
}

func (t *tail) reason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	ls := strings.Split(strings.TrimSpace(string(t.b)), "\n")
	for _, l := range ls { // the first complaint says why, the later ones only that
		if _, why, ok := strings.Cut(l, "error loading model: "); ok {
			if strings.Contains(why, "unknown model architecture") {
				why += ". A newer engine may know it: grai engine"
			}
			return strings.TrimSpace(why)
		}
	}
	for i := len(ls) - 1; i >= 0; i-- {
		if l := strings.ToLower(ls[i]); strings.Contains(l, "error") || strings.Contains(l, "failed") {
			return strings.TrimSpace(ls[i])
		}
	}
	return strings.TrimSpace(ls[len(ls)-1])
}

func (e *Engine) alive() bool {
	if e.cmd == nil {
		return false
	}
	select {
	case <-e.dead:
		return false
	default:
		return true
	}
}

func (e *Engine) stop() {
	if e.cmd != nil {
		e.cmd.Process.Kill()
		<-e.dead
		e.cmd = nil
	}
	e.model, e.seen = "", nil
}

// Forget makes sure nothing of an agent stays in the engine's memory once
// its drive is gone. Restarting is the one way that is certain to work.
func (e *Engine) Forget(agent string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen[agent] {
		e.stop()
	}
}

// Saw notes that an agent's text has reached the engine by way of another.
func (e *Engine) Saw(agent string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen != nil {
		e.seen[agent] = true
	}
}

func (e *Engine) Stop() { e.mu.Lock(); e.stop(); e.mu.Unlock() }

// Use loads a model unless it is loaded already.
func (e *Engine) Use(ctx context.Context, m Model, cfg Config, agent string, loading func()) (Backend, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	args := strings.Join(cfg.EngineArgs, "\x00") + strconv.Itoa(cfg.Context)
	if !e.alive() || e.model != m.path || e.args != args {
		e.stop()
		loading()
		err := e.start(ctx, m, cfg)
		if err != nil && ctx.Err() == nil {
			// A broken graphics driver shouldn't mean no answer at all.
			if e.start(ctx, m, cfg, "--device", "none") == nil {
				e.onCPU, err = true, nil
			}
		}
		if err != nil {
			e.stop()
			return Backend{}, err
		}
		e.model, e.args, e.seen = m.path, args, map[string]bool{}
	}
	e.seen[agent] = true
	return Backend{URL: e.url, Key: e.key, Model: m.Name, Ctx: e.ctx, Tools: e.tools, Max: e.max, Engine: true}, nil
}

func (e *Engine) start(ctx context.Context, m Model, cfg Config, extra ...string) error {
	bin := engineBin()
	if bin == "" {
		return errors.New("the engine isn't installed yet. Run: grai engine")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	n := cfg.size()
	args := []string{"-m", m.path, "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"-c", strconv.Itoa(n), "-np", "1", "--jinja", "--cache-ram", "1024", "--sleep-idle-seconds", "900"}
	args = append(append(args, extra...), cfg.EngineArgs...)
	e.key, e.url = rand.Text(), fmt.Sprintf("http://127.0.0.1:%d", port)
	e.log, e.onCPU = &tail{}, false
	c := engineCmd(context.Background(), bin, args...)
	c.Env = append(c.Env, "LLAMA_API_KEY="+e.key)
	c.Stdout, c.Stderr = e.log, e.log
	if err := c.Start(); err != nil {
		return err
	}
	e.cmd, e.dead = c, make(chan struct{})
	go func(dead chan struct{}) { c.Wait(); close(dead) }(e.dead)
	for {
		select {
		case <-e.dead:
			return fmt.Errorf("the engine could not load %s: %s", m.Name, e.log.reason())
		case <-ctx.Done():
			e.stop()
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		if res, err := client.Get(e.url + "/health"); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
	}
	e.ctx, e.max = n, 0
	var p struct {
		D struct {
			N int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Caps struct {
			Tools bool `json:"supports_tools"`
			Calls bool `json:"supports_tool_calls"`
		} `json:"chat_template_caps"`
	}
	req, _ := http.NewRequest("GET", e.url+"/props", nil)
	req.Header.Set("Authorization", "Bearer "+e.key)
	if res, err := client.Do(req); err == nil {
		json.NewDecoder(res.Body).Decode(&p)
		res.Body.Close()
		if p.D.N > 0 {
			e.ctx = p.D.N
		}
		e.tools = p.Caps.Tools && p.Caps.Calls
	}
	var ms struct {
		Data []struct {
			Meta struct {
				Train int `json:"n_ctx_train"`
			}
		}
	}
	req, _ = http.NewRequest("GET", e.url+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+e.key)
	if res, err := client.Do(req); err == nil {
		json.NewDecoder(res.Body).Decode(&ms)
		res.Body.Close()
		if len(ms.Data) > 0 {
			e.max = ms.Data[0].Meta.Train
		}
	}
	return nil
}

// Backend is anything that speaks the OpenAI chat protocol.
type Backend struct {
	URL, Key, Model string
	Ctx             int
	Engine          bool
	Ollama          bool // speaks Ollama's own protocol
	Run             bool // the agent may run commands
	Web             bool // the agent may open web pages
	Max             int  // the longest context the model was made for, if known
	counted         func(prompt, answer int)
	Tools           bool // the model can call tools, so the agent can remember
}

type ChatMsg struct {
	Role    string     `json:"role"`
	Content string     `json:"content"`
	Calls   []ToolCall `json:"tool_calls,omitempty"`
	CallID  string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Func struct {
		Name string `json:"name"`
		Args string `json:"arguments"`
	} `json:"function"`
}

// Chat streams an answer. think is called while the model reasons silently.
func (b Backend) Chat(ctx context.Context, msgs []ChatMsg, thinking bool, delta func(string), think func()) (calls []ToolCall, speed float64, err error) {
	if b.Ollama {
		return b.chatOllama(ctx, msgs, thinking, delta, think)
	}
	body := map[string]any{"model": b.Model, "messages": msgs, "stream": true}
	if b.Tools {
		body["tools"] = toolList(b.Run, b.Web)
	}
	if b.Engine {
		body["chat_template_kwargs"] = map[string]any{"enable_thinking": thinking}
		body["cache_prompt"] = true
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	js, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", b.URL+"/v1/chat/completions", bytes.NewReader(js))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if b.Key != "" {
		req.Header.Set("Authorization", "Bearer "+b.Key)
	}
	// No header timeout: a large prompt on a slow computer takes a while.
	res, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	type apiErr struct {
		Message string `json:"message"`
	}
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		var e struct{ Error apiErr }
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			return nil, 0, errors.New(e.Error.Message)
		}
		return nil, 0, fmt.Errorf("the model server answered %s", res.Status)
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 4<<20)
	finished := false
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return calls, speed, nil
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content   string
					Reasoning string `json:"reasoning_content"`
					Calls     []struct {
						Index int
						ToolCall
					} `json:"tool_calls"`
				}
				Finish string `json:"finish_reason"`
			}
			Timings struct {
				Speed float64 `json:"predicted_per_second"`
			}
			Usage *struct {
				Prompt int `json:"prompt_tokens"`
				Answer int `json:"completion_tokens"`
			}
			Error *apiErr
		}
		if json.Unmarshal([]byte(data), &c) != nil {
			continue
		}
		if c.Error != nil {
			return nil, 0, errors.New(c.Error.Message)
		}
		if c.Usage != nil && b.counted != nil {
			b.counted(c.Usage.Prompt, c.Usage.Answer)
		}
		if c.Timings.Speed > 0 {
			speed = c.Timings.Speed
		}
		for _, ch := range c.Choices {
			if ch.Delta.Reasoning != "" {
				think()
			}
			if ch.Delta.Content != "" {
				delta(ch.Delta.Content)
			}
			for _, p := range ch.Delta.Calls { // calls arrive in pieces too
				if p.Index < 0 || p.Index > 32 {
					continue
				}
				for len(calls) <= p.Index {
					calls = append(calls, ToolCall{ID: fmt.Sprint("call", len(calls)), Type: "function"})
				}
				t := &calls[p.Index]
				if p.ID != "" {
					t.ID = p.ID
				}
				t.Func.Name += p.Func.Name
				t.Func.Args += p.Func.Args
			}
			finished = finished || ch.Finish != ""
		}
	}
	if err := sc.Err(); err != nil {
		return calls, speed, err
	}
	if !finished {
		return calls, speed, errors.New("the model stopped in the middle of its answer")
	}
	return calls, speed, nil
}

func remote(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())
}

func serverModels(cfg Config) (out []Model) {
	if cfg.Server == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimSuffix(cfg.Server, "/")+"/v1/models", nil)
	if err != nil {
		return nil
	}
	if cfg.ServerKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.ServerKey)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var l struct{ Data []struct{ ID string } }
	json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&l)
	for _, m := range l.Data {
		out = append(out, Model{Name: m.ID, Source: "server"})
	}
	return out
}

// Fetching the engine.

type release struct {
	Tag    string `json:"tag_name"`
	Assets []asset
}

type asset struct {
	Name   string
	Size   int64
	Digest string
	URL    string `json:"browser_download_url"`
}

var releasesURL = "https://api.github.com/repos/ggml-org/llama.cpp/releases"

// variants are the kinds of engine that llama.cpp builds for this system. The
// first is the default.
var variants = variantsFor(runtime.GOOS)

func variantsFor(system string) []string {
	if system == "darwin" {
		return []string{"metal"}
	}
	return []string{"vulkan", "cuda", "rocm", "cpu"}
}

// pickAssets finds the files for one variant. Vulkan is the default: one small
// build that works with AMD, Intel and NVIDIA cards. On a Mac there is one
// build for everything.
func pickAssets(as []asset, system, variant, arch string, driver int) []asset {
	mid := map[string]string{"cpu": "", "vulkan": "vulkan-", "cuda": `cuda-([\d.]+)-`, "rocm": `rocm-([\d.]+)-`}[variant]
	at, end := "ubuntu-", `\.tar\.gz`
	switch system {
	case "darwin":
		at, mid = "macos-", ""
	case "windows":
		at, end = "win-", `\.zip`
		if variant == "cpu" {
			mid = "cpu-"
		}
	}
	re := regexp.MustCompile(`^llama-b\d+-bin-` + at + mid + arch + end + `$`)
	type hit struct {
		a asset
		v float64
	}
	var hits []hit
	for _, a := range as {
		m := re.FindStringSubmatch(a.Name)
		if m == nil {
			continue
		}
		h := hit{a: a}
		if len(m) > 1 {
			h.v, _ = strconv.ParseFloat(m[1], 64)
		}
		if variant == "cuda" && h.v >= 13 && driver < 580 {
			continue // CUDA 13 needs a newer driver
		}
		hits = append(hits, h)
	}
	if len(hits) == 0 {
		return nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].v > hits[j].v })
	out := []asset{hits[0].a}
	for _, a := range as {
		if a.Name == "cudart-"+buildRe.ReplaceAllString(out[0].Name, "-") || a.Name == "cudart-"+out[0].Name { // Windows leaves the build out
			out = append(out, a)
		}
	}
	return out
}

var buildRe = regexp.MustCompile(`-b\d+-`)

func nvidiaDriver() int {
	b, _ := os.ReadFile("/proc/driver/nvidia/version")
	if runtime.GOOS == "windows" {
		c := exec.Command("nvidia-smi", "--query-gpu=driver_version", "--format=csv,noheader")
		child(c)
		b, _ = c.Output()
		b = append([]byte(" "), b...)
	}
	if m := regexp.MustCompile(`\s(\d{3})\.\d+`).FindSubmatch(b); m != nil {
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return 0
}

// findReleases puts the build behind the latest stable release first. Stable
// releases hold no programs, only a file that names the build they stand for.
func findReleases(ctx context.Context) ([]release, error) {
	var stable, build release
	if getJSON(ctx, releasesURL+"/latest", &stable) == nil {
		for _, a := range stable.Assets {
			if a.Name != "nightly-tag.txt" {
				continue
			}
			res, err := fetch(ctx, a.URL, 0)
			if err != nil {
				break
			}
			b, _ := io.ReadAll(io.LimitReader(res.Body, 64))
			res.Body.Close()
			tag := strings.TrimSpace(string(b))
			if regexp.MustCompile(`^b\d+$`).MatchString(tag) && getJSON(ctx, releasesURL+"/tags/"+tag, &build) == nil {
				break
			}
		}
	}
	var recent []release
	err := getJSON(ctx, releasesURL+"?per_page=15", &recent)
	if len(build.Assets)+len(stable.Assets) > 0 {
		err = nil
	}
	return append([]release{build, stable}, recent...), err
}

// getEngine downloads the engine. It calls ready when the new one is about to
// take the place of the old one, because Windows can't move a running program.
func getEngine(ctx context.Context, variant string, progress func(done, total int64), ready func()) (string, error) {
	if variant == "" {
		variant = variants[0]
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		return "", errors.New("llama.cpp has no ready-made build for this processor. Build llama-server yourself and put it in your PATH")
	}
	rels, err := findReleases(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range rels {
		as := pickAssets(r.Assets, runtime.GOOS, variant, arch, nvidiaDriver())
		if as == nil {
			continue
		}
		if err := os.MkdirAll(dataDir(), 0o755); err != nil {
			return "", err
		}
		tmp, err := os.MkdirTemp(dataDir(), "engine-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		var total, done int64
		for _, a := range as {
			total += a.Size
		}
		if err := room(tmp, total*3); err != nil {
			return "", err
		}
		for _, a := range as {
			sum, ok := strings.CutPrefix(a.Digest, "sha256:")
			if !ok {
				return "", errors.New("the release lists no checksum for " + a.Name)
			}
			file := filepath.Join(tmp, "download")
			if err := download(ctx, a.URL, file, sum, func(n int64) { progress(done+n, total) }); err != nil {
				return "", err
			}
			if err := unpack(file, filepath.Join(tmp, "new")); err != nil {
				return "", err
			}
			os.Remove(file)
			done += a.Size
		}
		bin := filepath.Join(tmp, "new", "llama-server"+exe)
		if out, err := engineCmd(ctx, bin, "--version").CombinedOutput(); err != nil {
			t := &tail{b: out}
			return "", fmt.Errorf("the downloaded engine doesn't run on this system: %v %s", err, t.reason())
		}
		os.WriteFile(filepath.Join(tmp, "new", "VERSION"), []byte(r.Tag+" "+variant+"\n"), 0o644)
		old := filepath.Join(tmp, "old")
		ready()
		os.Rename(engineDir(), old)
		if err := os.Rename(filepath.Join(tmp, "new"), engineDir()); err != nil {
			os.Rename(old, engineDir())
			return "", err
		}
		return r.Tag + " (" + variant + ")", nil
	}
	return "", fmt.Errorf("no recent llama.cpp release has a %s build for this computer", variant)
}

// unpack puts every file of an archive into one flat folder.
func unpack(file, dest string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return untar(file, dest)
	}
	defer z.Close()
	os.MkdirAll(dest, 0o755)
	for _, f := range z.File {
		name := path.Base(strings.ReplaceAll(f.Name, `\`, "/"))
		if f.FileInfo().IsDir() || !f.Mode().IsRegular() || name == "." || name == ".." || name == "/" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.Create(filepath.Join(dest, name))
		if err == nil {
			_, err = io.Copy(w, r)
			if e := w.Close(); err == nil {
				err = e
			}
		}
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// untar puts every file of the archive into one flat folder.
func untar(file, dest string) error {
	os.MkdirAll(dest, 0o755)
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Base(h.Name)
		out := filepath.Join(dest, name)
		if name == "." || name == ".." || name == "/" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			if h.Linkname == filepath.Base(h.Linkname) && h.Linkname != ".." {
				os.Remove(out)
				os.Symlink(h.Linkname, out)
			}
		case tar.TypeReg:
			os.Remove(out)
			w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644|os.FileMode(h.Mode&0o111))
			if err != nil {
				return err
			}
			_, err = io.Copy(w, t)
			if e := w.Close(); err == nil {
				err = e
			}
			if err != nil {
				return err
			}
		}
	}
}
