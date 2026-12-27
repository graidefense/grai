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
	"syscall"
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

func findBrowser() string {
	for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "brave-browser", "brave", "microsoft-edge", "vivaldi"} {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

// toggle opens the window, or closes it if it is open. This is what the
// hotkey runs.
func (w *window) toggle() (string, error) {
	w.mu.Lock()
	if c := w.cmd; c != nil {
		w.cmd = nil
		w.mu.Unlock()
		c.Process.Signal(syscall.SIGTERM)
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
	if len(w.env) == 0 {
		return "", errors.New("there is no graphical desktop here. The terminal chat works without one: grai")
	}
	bin := findBrowser()
	if bin == "" { // Firefox and others: an ordinary tab
		c := exec.Command("xdg-open", w.url())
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
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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

// links are the only web pages the window can open. They go to the owner's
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
	c := exec.Command("xdg-open", u)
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
		w.cmd.Process.Signal(syscall.SIGTERM)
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

func notify(title, text string) {
	if p, err := exec.LookPath("notify-send"); err == nil && root == "" {
		exec.Command(p, "-a", "grai", "-i", iconFile(), "--", title, text).Start()
	}
}

// The setup steps below change the owner's desktop, so each one is only run
// after a yes in `grai setup`.

const keysPath = "org.gnome.settings-daemon.plugins.media-keys"

func gnome() bool {
	_, err := exec.LookPath("gsettings")
	return err == nil && strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "GNOME")
}

// addKey keeps existing shortcuts and adds ours to GNOME's list.
func addKey(list, path string) string {
	list = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(list), "@as"))
	if strings.Contains(list, "'"+path+"'") {
		return list
	}
	inner := strings.TrimSpace(strings.Trim(list, "[]"))
	if inner != "" {
		inner += ", "
	}
	return "[" + inner + "'" + path + "']"
}

const ourKey = "/org/gnome/settings-daemon/plugins/media-keys/custom-keybindings/grai/"

func setHotkey(bin string) error {
	const p = ourKey
	out, err := exec.Command("gsettings", "get", keysPath, "custom-keybindings").Output()
	if err != nil {
		return err
	}
	key := keysPath + ".custom-keybinding:" + p
	for _, c := range [][]string{
		{"set", key, "name", variant("grai")},
		{"set", key, "command", variant(quote(bin) + " window")},
		{"set", key, "binding", variant("<Super>g")},
		{"set", keysPath, "custom-keybindings", addKey(string(out), p)},
	} {
		if b, err := exec.Command("gsettings", c...).CombinedOutput(); err != nil {
			return fmt.Errorf("gsettings: %s", strings.TrimSpace(string(b)))
		}
	}
	return nil
}

// variant writes a string the way gsettings reads it. A bare string only works
// as long as it doesn't begin with a quote.
func variant(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func hotkeyHelp(bin string) string {
	return `Add one line to your desktop's settings, then Super+G opens and closes the window:

  sway or i3   bindsym Mod4+g exec ` + bin + ` window
  Hyprland     bind = SUPER, G, exec, ` + bin + ` window
  KDE Plasma   System Settings, Keyboard, Shortcuts, Add New, Command: ` + bin + ` window
  Xfce         Settings, Keyboard, Application Shortcuts, Add: ` + bin + ` window`
}

func autostartFile() string {
	return filepath.Join(filepath.Dir(configDir()), "autostart", "grai.desktop")
}

func setAutostart(bin string) error {
	if err := mkdir(filepath.Dir(autostartFile())); err != nil {
		return err
	}
	return os.WriteFile(autostartFile(), []byte(desktopFile("grai", `"`+bin+`" serve`)+"X-GNOME-Autostart-enabled=true\nNoDisplay=true\n"), 0o644)
}

//go:embed icon.svg
var icon []byte

func iconFile() string { return filepath.Join(dataDir(), "icon.svg") }

func launcherFile() string {
	return filepath.Join(filepath.Dir(dataDir()), "applications", "grai.desktop")
}

// refreshIcon brings the icon of an earlier version up to date. It only
// touches the menu entry if the owner has one.
func refreshIcon() {
	os.WriteFile(iconFile(), icon, 0o644)
	b, err := os.ReadFile(launcherFile())
	if err != nil {
		return
	}
	ls := strings.Split(string(b), "\n")
	for i, l := range ls {
		if strings.HasPrefix(l, "Icon=") {
			ls[i] = "Icon=" + iconFile()
		}
	}
	if s := strings.Join(ls, "\n"); s != string(b) {
		os.WriteFile(launcherFile(), []byte(s), 0o644)
	}
}

func setLauncher(bin string) error {
	if err := mkdir(filepath.Dir(launcherFile())); err != nil {
		return err
	}
	if err := os.WriteFile(iconFile(), icon, 0o644); err != nil {
		return err
	}
	return os.WriteFile(launcherFile(), []byte(desktopFile("grai", `"`+bin+`" window`)+"StartupWMClass=grai\nCategories=Utility;\nIcon="+iconFile()+"\n"), 0o644)
}

func desktopFile(name, cmd string) string {
	return "[Desktop Entry]\nType=Application\nName=" + name + "\nComment=Talk to the agents on your drives\nExec=" + cmd + "\nTerminal=false\n"
}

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
	home, _ := os.UserHomeDir()
	if to := filepath.Join(home, ".local/bin/grai"); !inPath(bin) && exists(to) {
		return to
	}
	return bin
}

func install(bin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	to := filepath.Join(home, ".local/bin/grai")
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
	return to, os.Rename(to+".new", to)
}
