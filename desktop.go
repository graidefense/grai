package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// window is the optional graphical interface: one page, shown in a small
// window of its own by a browser that is already installed.
type window struct {
	mu  sync.Mutex
	url func() string
	env []string
	cmd *exec.Cmd
}

var desktopVars = []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_SESSION_TYPE", "XDG_CURRENT_DESKTOP", "DBUS_SESSION_BUS_ADDRESS"}

func desktopEnv() map[string]string {
	m := map[string]string{}
	for _, k := range desktopVars {
		if v := os.Getenv(k); v != "" {
			m[k] = v
		}
	}
	return m
}

func (w *window) setEnv(m map[string]string) {
	if m["DISPLAY"] == "" && m["WAYLAND_DISPLAY"] == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.env = nil
	for _, k := range desktopVars {
		if v := m[k]; v != "" {
			w.env = append(w.env, k+"="+v)
		}
	}
}

func (w *window) environ() []string {
	var out []string
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		known := false
		for _, d := range desktopVars {
			known = known || k == d
		}
		if !known {
			out = append(out, e)
		}
	}
	return append(out, w.env...)
}

// toggle opens the window, or closes it if it is open. This is what the
// hotkey runs.
func (w *window) toggle() (string, error) {
	w.mu.Lock()
	if c := w.cmd; c != nil {
		w.cmd = nil
		w.mu.Unlock()
		closeWindow(c.Process)
		return "closed", nil
	}
	w.mu.Unlock()
	return w.open()
}

func (w *window) open() (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cmd != nil {
		return "open", nil
	}
	if !hasDesktop(w.env) {
		return "", errors.New("there is no graphical desktop here. The terminal chat works without one: grai")
	}
	bin := findBrowser()
	if bin == "" { // Firefox and others: an ordinary tab
		c := openURL(w.url())
		c.Env = w.environ()
		if err := c.Run(); err != nil {
			return "", errors.New("no browser found to show the window in")
		}
		return "opened in your browser", nil
	}
	profile := filepath.Join(stateDir(), "window")
	if strings.HasPrefix(bin, "/snap/") { // snaps can't see hidden folders
		home, _ := os.UserHomeDir()
		profile = filepath.Join(home, "snap", filepath.Base(bin), "common", "grai")
	}
	args := []string{"--app=" + w.url(), "--user-data-dir=" + profile, "--class=grai", "--window-size=960,720",
		"--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-extensions", "--disable-background-networking",
		// Browsers talk to their makers in the background. This one holds
		// private conversations, so it can reach this computer and nothing else.
		// Everything else is sent to a proxy that doesn't exist. (The more
		// direct --host-resolver-rules makes Chromium show a warning.)
		"--proxy-server=socks5://127.0.0.1:9", "--proxy-bypass-list=127.0.0.1"}
	args = append(args, strings.Fields(os.Getenv("GRAI_BROWSER_ARGS"))...)
	c := exec.Command(bin, args...)
	c.Env = w.environ()
	apart(c)
	if err := c.Start(); err != nil {
		return "", err
	}
	w.cmd = c
	go func() {
		c.Wait()
		w.mu.Lock()
		if w.cmd == c {
			w.cmd = nil
		}
		w.mu.Unlock()
	}()
	return "opened", nil
}

// links are the only web pages the window can open. They go to the user's
// ordinary browser, because the window itself has no way out.
var links = map[string]string{
	"fram":      "https://machdyne.com/ferrit/",
	"kaltstahl": "https://machdyne.com/product/kaltstahl-storage-device/",
}

func (w *window) link(name string) error {
	u := links[name]
	if u == "" {
		return errors.New("unknown link")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	c := openURL(u)
	c.Env = w.environ()
	if err := c.Run(); err != nil {
		return errors.New("your browser didn't open. The address is " + u)
	}
	return nil
}

func (w *window) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cmd != nil {
		closeWindow(w.cmd.Process)
		w.cmd = nil
	}
}

// greet reacts to a plugged-in drive when nobody has grai open. A hub full of
// drives arrives as eight events, so they are gathered into one.
var greeting struct {
	sync.Mutex
	names []string
	timer *time.Timer
}

func (a *App) greet(in []*AgentInfo) {
	greeting.Lock()
	defer greeting.Unlock()
	for _, x := range in {
		greeting.names = append(greeting.names, x.Title)
	}
	if greeting.timer != nil {
		greeting.timer.Stop()
	}
	greeting.timer = time.AfterFunc(2*time.Second, func() {
		greeting.Lock()
		names := greeting.names
		greeting.names = nil
		greeting.Unlock()
		a.subMu.Lock()
		watched := len(a.subs) > 0
		a.subMu.Unlock()
		a.mu.Lock()
		quiet := a.cfg.Quiet
		a.mu.Unlock()
		if watched || quiet {
			return
		}
		verb := " is here"
		if len(names) > 1 {
			verb = " are here"
		}
		if _, err := a.win.open(); err != nil {
			notify(join(names)+verb, "Open grai to talk.")
		}
	})
}

func join(names []string) string {
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	case n > 4:
		return fmt.Sprintf("%s and %d other agents", names[0], n-1)
	default:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
}

// The setup steps below change the user's desktop, so each one is only run
// after a yes in `grai setup`.

// quote makes a text safe for the shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// inPath says whether grai lies where the shell looks. If not, setup offers to
// install it, because a hotkey needs an address that stays.
func inPath(bin string) bool {
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d == filepath.Dir(bin) {
			return true
		}
	}
	return false
}

// stable is the address of an installed grai, if there is one.
func stable(bin string) string {
	if to := installedAt(); !inPath(bin) && exists(to) {
		return to
	}
	return bin
}

func install(bin string) (string, error) {
	to := installedAt()
	b, err := os.ReadFile(bin)
	if err != nil {
		return "", err
	}
	if err := mkdir(filepath.Dir(to)); err != nil {
		return "", err
	}
	if err := os.WriteFile(to+".new", b, 0o755); err != nil {
		return "", err
	}
	if exe != "" { // Windows doesn't replace a program that runs, but lets it be renamed
		os.Remove(to + ".old")
		os.Rename(to, to+".old")
	}
	if err := os.Rename(to+".new", to); err != nil {
		return "", err
	}
	return to, addToPath(filepath.Dir(to))
}

//go:embed icon.svg
var icon []byte

func iconFile() string { return filepath.Join(dataDir(), "icon.svg") }
