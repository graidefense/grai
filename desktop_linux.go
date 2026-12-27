package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Everything here belongs to the Linux desktop.

// hasDesktop says whether there is a screen to show a window on.
func hasDesktop(env []string) bool { return len(env) > 0 }

func findBrowser() string {
	for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "brave-browser", "brave", "microsoft-edge", "vivaldi"} {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

func openURL(u string) *exec.Cmd { return exec.Command("xdg-open", u) }

func notify(title, text string) {
	if p, err := exec.LookPath("notify-send"); err == nil && root == "" {
		exec.Command(p, "-a", "grai", "-i", iconFile(), "--", title, text).Start()
	}
}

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

func launcherFile() string {
	return filepath.Join(filepath.Dir(dataDir()), "applications", "grai.desktop")
}

// refreshIcon brings the icon of an earlier version up to date. It only
// touches the menu entry if the user has one.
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

func hasAutostart() bool { return exists(autostartFile()) }

func clearAutostart() error {
	if err := os.Remove(autostartFile()); !os.IsNotExist(err) {
		return err
	}
	return nil
}

func installedAt() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/bin/grai")
}

// addToPath has nothing to do: most systems look in ~/.local/bin once it exists.
func addToPath(string) error { return nil }

const installPlace = "~/.local/bin"
