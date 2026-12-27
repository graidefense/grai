package main

import (
	"html"
	"os"
	"os/exec"
	"path/filepath"
)

// Everything here belongs to macOS.

func hasDesktop([]string) bool { return os.Getenv("SSH_CONNECTION") == "" }

func findBrowser() string {
	home, _ := os.UserHomeDir()
	for _, a := range []string{"Google Chrome", "Chromium", "Brave Browser", "Microsoft Edge", "Vivaldi"} {
		for _, d := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if p := filepath.Join(d, a+".app", "Contents/MacOS", a); exists(p) {
				return p
			}
		}
	}
	return ""
}

func openURL(u string) *exec.Cmd { return exec.Command("/usr/bin/open", u) }

func notify(title, text string) {
	if root == "" { // the texts are arguments, so they can't be taken for a script
		exec.Command("/usr/bin/osascript", "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", title, text).Start()
	}
}

func gnome() bool            { return false }
func setHotkey(string) error { return nil }

const (
	keysPath = ""
	ourKey   = ""
)

func hotkeyHelp(bin string) string {
	return `To open and close the window with a key, make a shortcut in the Shortcuts app:
add the action Run Shell Script with this line, then give the shortcut a key.

  ` + bin + ` window`
}

func autostartFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/LaunchAgents/com.graidefense.grai.plist")
}

func hasAutostart() bool { return exists(autostartFile()) }

func setAutostart(bin string) error {
	if err := mkdir(filepath.Dir(autostartFile())); err != nil {
		return err
	}
	return os.WriteFile(autostartFile(), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>com.graidefense.grai</string>
<key>ProgramArguments</key><array><string>`+html.EscapeString(bin)+`</string><string>serve</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`), 0o644)
}

func clearAutostart() error {
	if err := os.Remove(autostartFile()); !os.IsNotExist(err) {
		return err
	}
	return nil
}

func refreshIcon() {}

// setLauncher makes a very small app that opens the window.
func setLauncher(bin string) error {
	home, _ := os.UserHomeDir()
	d := filepath.Join(home, "Applications/grai.app/Contents")
	if err := mkdir(filepath.Join(d, "MacOS")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(d, "Info.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>grai</string>
<key>CFBundleIdentifier</key><string>com.graidefense.grai.window</string>
<key>CFBundleExecutable</key><string>grai</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
`), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d, "MacOS/grai"), []byte("#!/bin/sh\nexec "+quote(bin)+" window\n"), 0o755)
}

func installedAt() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/bin/grai")
}

// addToPath tells the shell of macOS about ~/.local/bin, once.
func addToPath(dir string) error {
	if inPath(filepath.Join(dir, "grai")) {
		return nil
	}
	home, _ := os.UserHomeDir()
	f, err := os.OpenFile(filepath.Join(home, ".zprofile"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("\nexport PATH=\"$HOME/.local/bin:$PATH\" # added by grai\n")
	return err
}

const installPlace = "~/.local/bin"
