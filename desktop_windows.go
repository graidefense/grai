package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Everything here belongs to Windows.

func hasDesktop([]string) bool { return true }

func findBrowser() string {
	for _, d := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
		for _, p := range []string{`Google\Chrome\Application\chrome.exe`, `Chromium\Application\chrome.exe`, `BraveSoftware\Brave-Browser\Application\brave.exe`,
			`Microsoft\Edge\Application\msedge.exe`, `Vivaldi\Application\vivaldi.exe`} {
			if p = filepath.Join(d, p); d != "" && exists(p) {
				return p
			}
		}
	}
	return ""
}

func openURL(u string) *exec.Cmd {
	c := exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	child(c)
	return c
}

// powershell runs a fixed script. Values go in through the environment, so
// that they can't be taken for commands.
func powershell(script string, env ...string) error {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop';"+script)
	c.Env = append(os.Environ(), env...)
	child(c)
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, clip(strings.TrimSpace(string(b)), 300))
	}
	return nil
}

func notify(title, text string) {
	if root != "" {
		return
	}
	go powershell(`Add-Type -AssemblyName System.Windows.Forms;
$n = New-Object System.Windows.Forms.NotifyIcon; $n.Icon = [System.Drawing.SystemIcons]::Information; $n.Visible = $true;
$n.ShowBalloonTip(8000, $env:GRAI_TITLE, $env:GRAI_TEXT, 'None'); Start-Sleep 9; $n.Dispose()`, "GRAI_TITLE="+title, "GRAI_TEXT="+text)
}

func gnome() bool            { return false }
func setHotkey(string) error { return nil }

const (
	keysPath = ""
	ourKey   = ""
)

func hotkeyHelp(string) string {
	return `To open and close the window with a key, let grai setup add it to the Start menu.
Then right-click grai there, choose Open file location, open the properties of
the shortcut and set a shortcut key, for example Ctrl+Alt+G.`
}

func programs() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`)
}

func shortcut(file, bin, args string) error {
	return powershell(`$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:GRAI_LINK); $s.TargetPath = $env:GRAI_BIN; $s.Arguments = $env:GRAI_ARGS; $s.WindowStyle = 7; $s.Save()`,
		"GRAI_LINK="+file, "GRAI_BIN="+bin, "GRAI_ARGS="+args)
}

func autostartFile() string { return filepath.Join(programs(), "Startup", "grai.lnk") }

func hasAutostart() bool { return exists(autostartFile()) }

func setAutostart(bin string) error { return shortcut(autostartFile(), bin, "start") }

func clearAutostart() error {
	if err := os.Remove(autostartFile()); !os.IsNotExist(err) {
		return err
	}
	return nil
}

func refreshIcon() {}

func setLauncher(bin string) error {
	return shortcut(filepath.Join(programs(), "grai.lnk"), bin, "window")
}

func installedAt() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), `Programs\grai\grai.exe`)
}

func addToPath(dir string) error {
	if inPath(filepath.Join(dir, "grai.exe")) {
		return nil
	}
	return powershell(`$p = [Environment]::GetEnvironmentVariable('Path','User'); if (($p -split ';') -notcontains $env:GRAI_DIR) { [Environment]::SetEnvironmentVariable('Path', ($p.TrimEnd(';') + ';' + $env:GRAI_DIR).TrimStart(';'), 'User') }`, "GRAI_DIR="+dir)
}

const installPlace = `%LOCALAPPDATA%\Programs\grai`
