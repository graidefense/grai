package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// SettingsView is what the window's settings show beyond the ordinary state.
type SettingsView struct {
	Name       string   `json:"name"`
	Window     bool     `json:"window"` // opens on plug-in
	HistoryKB  int      `json:"history_kb"`
	Start      bool     `json:"start"`  // starts at login
	Hotkey     string   `json:"hotkey"` // on, off, or empty where grai can't set it
	HotkeyHelp string   `json:"hotkey_help"`
	Folders    []string `json:"folders"`
	Context    int      `json:"context"`
	EngineArgs []string `json:"engine_args"`
	Server     string   `json:"server"`
	HasKey     bool     `json:"has_key"`  // the key itself is never shown again
	Work       string   `json:"work"`     // how agents with tools are told to work
	WorkOwn    bool     `json:"work_own"` // the user changed it
	Sandbox    string   `json:"sandbox"`  // why commands can't run here
	Leaks      []string `json:"leaks"`
	Absent     []Absent `json:"absent"`
	File       string   `json:"file"`
}

// Absent is an agent that has permissions here but isn't plugged in.
type Absent struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Runs bool   `json:"runs"`
	Web  bool   `json:"web"`
}

func (a *App) settings() SettingsView {
	self, _ := os.Executable()
	v := SettingsView{Sandbox: sandbox(), Start: hasAutostart(), HotkeyHelp: hotkeyHelp(stable(self)),
		File: filepath.Join(configDir(), "config.json"), Folders: []string{}, EngineArgs: []string{}, Leaks: []string{}, Absent: []Absent{}}
	if gnome() {
		v.Hotkey = "off"
		if hasHotkey() {
			v.Hotkey = "on"
		}
	}
	v.Work = a.habits()
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cfg
	v.WorkOwn = c.Work != nil
	v.Name, v.Window, v.HistoryKB, v.Context, v.Server, v.HasKey = c.Name, !c.Quiet, c.HistoryKB, c.Context, c.Server, c.ServerKey != ""
	if v.HistoryKB == 0 {
		v.HistoryKB = 32
	}
	v.Context = c.size()
	v.Folders = append(v.Folders, c.Folders...)
	v.EngineArgs = append(v.EngineArgs, c.EngineArgs...)
	v.Leaks = append(v.Leaks, a.leaks()...)
	here := map[string]bool{}
	for _, in := range a.agents {
		here[in.key] = true
	}
	for k := range a.st.Allowed {
		if !here[k] {
			v.Absent = append(v.Absent, Absent{k, keyName(k), a.st.Access[k].Run, a.st.Access[k].Web})
		}
	}
	sort.Slice(v.Absent, func(i, j int) bool { return v.Absent[i].Name+v.Absent[i].Key < v.Absent[j].Name+v.Absent[j].Key })
	return v
}

// configure changes one global setting.
func (a *App) configure(name, value string) error {
	value = strings.TrimSpace(value)
	yes := value == "true"
	number := func(lo, hi int) (int, error) {
		n, err := strconv.Atoi(value)
		if err != nil || n < lo || n > hi {
			return 0, errors.New("choose a number from " + strconv.Itoa(lo) + " to " + strconv.Itoa(hi))
		}
		return n, nil
	}
	reload := false
	var set func(*Config)
	switch name {
	case "name":
		if value == "" || len(value) > 40 || strings.ContainsAny(value, ":<>[]\n\r\t") {
			return errors.New("use a short name without special characters")
		}
		set = func(c *Config) { c.Name = value }
	case "window":
		set = func(c *Config) { c.Quiet = !yes }
	case "work":
		if len(value) > 4000 {
			return errors.New("this is too long. The model reads it before every answer, so keep it under 4000 characters")
		}
		set = func(c *Config) {
			c.Work = &value
			if value == workHelp {
				c.Work = nil
			}
		}
	case "work_original":
		set = func(c *Config) { c.Work = nil }
	case "thinking":
		set = func(c *Config) { c.Thinking = yes }
	case "history_kb":
		n, err := number(1, 1024)
		if err != nil {
			return err
		}
		set = func(c *Config) { c.HistoryKB = n }
	case "context":
		n, err := number(2048, 1<<20)
		if err != nil {
			return err
		}
		set = func(c *Config) { c.Context = n }
	case "server":
		if u, err := url.Parse(value); value != "" && (err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil) {
			return errors.New("an address looks like http://192.168.1.5:8080")
		}
		// A key belongs to one server. It must not be sent to another.
		set = func(c *Config) {
			if c.Server != value {
				c.Server, c.ServerKey = value, ""
			}
		}
		reload = true
	case "server_key":
		set = func(c *Config) { c.ServerKey = value }
		reload = true
	case "forget_folder":
		set = func(c *Config) {
			c.Folders = slices.DeleteFunc(slices.Clone(c.Folders), func(f string) bool { return f == value })
		}
	case "start", "hotkey":
		return a.desktopSetting(name, yes)
	default:
		return errors.New("there is no setting called " + name)
	}
	a.mu.Lock()
	set(&a.cfg)
	err := a.cfg.save()
	a.mu.Unlock()
	a.emit(Event{Type: "state"})
	if reload {
		go a.reloadModels()
	}
	return err
}

func (a *App) desktopSetting(name string, yes bool) error {
	if !yes {
		if name == "start" {
			return clearAutostart()
		}
		return removeHotkey()
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	// Both need a program that stays in one place.
	if bin != stable(bin) || !inPath(bin) {
		if bin, err = install(bin); err != nil {
			return err
		}
	}
	if name == "start" {
		return setAutostart(bin)
	}
	return setHotkey(bin)
}

// forget takes back every permission of an agent that isn't here.
func (a *App) forgetAgent(key string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, in := range a.agents {
		if in.key == key {
			return errors.New(in.Title + " is here. Use its switch instead")
		}
	}
	a.drop(key)
	a.st.save()
	return nil
}

func hasHotkey() bool {
	out, err := exec.Command("gsettings", "get", keysPath, "custom-keybindings").Output()
	return err == nil && strings.Contains(string(out), "'"+ourKey+"'")
}

func removeHotkey() error {
	out, err := exec.Command("gsettings", "get", keysPath, "custom-keybindings").Output()
	if err != nil {
		return err
	}
	return exec.Command("gsettings", "set", keysPath, "custom-keybindings", dropKey(string(out), ourKey)).Run()
}

// dropKey takes our shortcut out of GNOME's list and keeps the others.
func dropKey(list, path string) string {
	var keep []string
	for _, k := range strings.Split(strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(list), "@as")), "[]"), ",") {
		if k = strings.TrimSpace(k); k != "" && k != "'"+path+"'" {
			keep = append(keep, k)
		}
	}
	if keep == nil {
		return "@as []"
	}
	return "[" + strings.Join(keep, ", ") + "]"
}
