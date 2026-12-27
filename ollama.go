package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Some models in Ollama's library are packed in a way that only Ollama can
// read. When llama.cpp refuses one of them, and Ollama is running, Ollama
// runs it for us. Its own API is used, because the OpenAI-compatible one
// can't set how much the model reads at once.

func ollamaURL() string {
	h := os.Getenv("OLLAMA_HOST")
	if h == "" || strings.HasPrefix(h, "0.0.0.0") {
		return ollamaLocal
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	if remote(h) {
		return ollamaLocal // never send an agent away without being told to
	}
	if strings.Count(h, ":") == 1 {
		h += ":11434"
	}
	return strings.TrimSuffix(h, "/")
}

func ollamaRuns() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := fetch(ctx, ollamaURL()+"/api/tags", 0)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

type ollamaCall struct {
	Func struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ollamaMsg struct {
	Role     string       `json:"role"`
	Content  string       `json:"content"`
	Thinking string       `json:"thinking,omitempty"`
	Calls    []ollamaCall `json:"tool_calls,omitempty"`
	ToolName string       `json:"tool_name,omitempty"`
}

func (b Backend) chatOllama(ctx context.Context, msgs []ChatMsg, thinking bool, delta func(string), think func()) (calls []ToolCall, speed float64, err error) {
	var out []ollamaMsg
	names := map[string]string{}
	for _, m := range msgs {
		o := ollamaMsg{Role: m.Role, Content: m.Content, ToolName: names[m.CallID]}
		for _, c := range m.Calls {
			names[c.ID] = c.Func.Name
			var x ollamaCall
			x.Func.Name, x.Func.Args = c.Func.Name, json.RawMessage(c.Func.Args)
			o.Calls = append(o.Calls, x)
		}
		out = append(out, o)
	}
	body := map[string]any{"model": b.Model, "messages": out, "stream": true, "think": thinking,
		"keep_alive": "15m", "options": map[string]any{"num_ctx": b.Ctx}}
	if b.Tools {
		body["tools"] = toolList(b.Run, b.Web)
	}
	js, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", b.URL+"/api/chat", bytes.NewReader(js))
	if err != nil {
		return nil, 0, err
	}
	res, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	for d := json.NewDecoder(res.Body); ; {
		var c struct {
			Message  ollamaMsg
			Error    string
			Done     bool
			Prompt   int     `json:"prompt_eval_count"`
			Count    float64 `json:"eval_count"`
			Duration float64 `json:"eval_duration"`
		}
		if err := d.Decode(&c); err != nil {
			if res.StatusCode != 200 {
				return nil, 0, fmt.Errorf("Ollama answered %s", res.Status)
			}
			if err == io.EOF {
				err = errors.New("Ollama stopped in the middle of its answer")
			}
			return calls, 0, err
		}
		if c.Error != "" {
			return nil, 0, errors.New("Ollama: " + c.Error)
		}
		if c.Message.Thinking != "" {
			think()
		}
		if c.Message.Content != "" {
			delta(c.Message.Content)
		}
		for _, x := range c.Message.Calls { // these arrive whole
			t := ToolCall{ID: fmt.Sprint("call", len(calls)), Type: "function"}
			t.Func.Name, t.Func.Args = x.Func.Name, string(x.Func.Args)
			calls = append(calls, t)
		}
		if c.Done {
			if b.counted != nil {
				b.counted(c.Prompt, int(c.Count))
			}
			if c.Duration > 0 {
				speed = c.Count / c.Duration * 1e9
			}
			return calls, speed, nil
		}
	}
}

// unloadOllama removes a model, and with it all it has read, from memory.
func unloadOllama(model string) {
	js, _ := json.Marshal(map[string]any{"model": model, "keep_alive": 0})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", ollamaURL()+"/api/generate", bytes.NewReader(js))
	if res, err := http.DefaultClient.Do(req); err == nil {
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
}

// throughOllama prepares Ollama for an agent. The engine and Ollama don't
// hold a model at the same time, since graphics memory is scarce.
func (a *App) throughOllama(id string, m Model, cfg Config) Backend {
	a.engine.Stop()
	name := strings.TrimPrefix(m.Name, "ollama:")
	a.mu.Lock()
	old := a.ollama
	if old != name {
		a.ollama, a.ollamaSeen = name, map[string]bool{}
	}
	a.ollamaSeen[id] = true
	able := !a.toolless[name]
	a.mu.Unlock()
	if old != "" && old != name {
		unloadOllama(old)
	}
	n := cfg.size()
	return Backend{URL: ollamaURL(), Model: name, Ctx: n, Tools: able, Ollama: true}
}

// leaveOllama unloads its model: when an agent it has read is unplugged (all
// is false), or when the engine takes over or grai stops (all is true).
func (a *App) leaveOllama(id string, all bool) {
	a.mu.Lock()
	name := ""
	if a.ollama != "" && (all || a.ollamaSeen[id]) {
		name, a.ollama, a.ollamaSeen = a.ollama, "", nil
	}
	a.mu.Unlock()
	if name != "" {
		unloadOllama(name)
	}
}
