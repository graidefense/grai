package main

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

// Config is ~/.config/grai/config.json. The user may edit it by hand.
type Config struct {
	Name       string   `json:"name"`                  // how you appear in the conversation
	Folders    []string `json:"folders,omitempty"`     // folders to treat like a drive
	Model      string   `json:"model,omitempty"`       // used when an agent has no preference
	Context    int      `json:"context,omitempty"`     // tokens the model reads at once
	HistoryKB  int      `json:"history_kb,omitempty"`  // history limit for new agents
	Thinking   bool     `json:"thinking,omitempty"`    // let models think before they answer
	Work       *string  `json:"work,omitempty"`        // how agents with tools should work, if not as grai says
	Quiet      bool     `json:"quiet,omitempty"`       // don't open the window on plug-in
	EngineArgs []string `json:"engine_args,omitempty"` // extra options for llama-server
	Server     string   `json:"server,omitempty"`      // use this OpenAI-compatible server too
	ServerKey  string   `json:"server_key,omitempty"`
}

// State is what this computer decided. None of it is written to a drive, and
// it holds no part of an agent beyond its name and a fingerprint.
type State struct {
	Allowed map[string]string    `json:"allowed"`
	Tasks   map[string]string    `json:"tasks"`
	LastRun map[string]time.Time `json:"last_run"`
	Model   map[string]string    `json:"model"`
	Saves   map[string]int64     `json:"saves"`
	Access  map[string]Rule      `json:"access"`
	Last    string               `json:"last,omitempty"`
}

func dir(env, fallback string) string {
	d := os.Getenv(env)
	if d == "" {
		home, _ := os.UserHomeDir()
		d = filepath.Join(home, fallback)
	}
	d = filepath.Join(d, "grai")
	os.MkdirAll(d, 0o700)
	return d
}

func configDir() string { return dir("XDG_CONFIG_HOME", ".config") }
func stateDir() string  { return dir("XDG_STATE_HOME", ".local/state") }
func dataDir() string   { return dir("XDG_DATA_HOME", ".local/share") }

func loadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func saveJSON(path string, v any) error {
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadConfig() (Config, error) {
	var c Config
	err := loadJSON(filepath.Join(configDir(), "config.json"), &c)
	if os.IsNotExist(err) {
		err = nil
	}
	if c.Name == "" {
		c.Name = "user"
		if u, e := user.Current(); e == nil && u.Username != "" {
			c.Name = u.Username
		}
	}
	return c, err
}

func (c Config) save() error { return saveJSON(filepath.Join(configDir(), "config.json"), c) }

func loadState() *State {
	s := &State{}
	loadJSON(filepath.Join(stateDir(), "state.json"), s)
	for _, m := range []*map[string]string{&s.Allowed, &s.Tasks, &s.Model} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	if s.LastRun == nil {
		s.LastRun = map[string]time.Time{}
	}
	if s.Saves == nil {
		s.Saves = map[string]int64{}
	}
	if s.Access == nil {
		s.Access = map[string]Rule{}
	}
	return s
}

func (s *State) save() { saveJSON(filepath.Join(stateDir(), "state.json"), s) }
