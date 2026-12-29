// grai is a small chat program for language models that run on your own
// computer. It knows the geist layout: plug in a drive and your agent is
// there, unplug it and the agent leaves with you.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

var version = "0.9.9"

const usage = `grai: talk to your agents

  grai                          chat in the terminal
  grai window                   open or close the window (this is what a hotkey runs)
  grai say TEXT                 ask one thing and print the answer
  grai setup                    engine, model, hotkey and start at login
  grai install                  put this program in its place, or update it

Agents. Each has one home: this computer or a drive.
  grai agents                   list them, and where they live
  grai new NAME [PLACE]         make one
  grai edit NAME                say who it is and how it should behave
  grai move NAME PLACE          take one with you, or bring it home
  grai copy NAME PLACE [NEWNAME]
  grai backup NAME [PLACE]      save a dated copy, on this computer unless you say where
  grai backups                  list the backups
  grai restore NAME [DATE] [PLACE]   where it lives now, unless you say where
  grai remove NAME              delete one
  grai give NAME FILE           copy a file to an agent that may run commands
  grai keep NAME FILE           add a file to its memory, for good
  grai files NAME               list its files, kept and temporary
  grai folder PATH              use a folder like a drive

Permission. Without it, an agent reads only its own memory.
  grai allow NAME               let an agent from a drive in on this computer
  grai allow NAME read NAME     let one agent read another's memory
  grai allow NAME read '*'      let it read everyone's, now and later (keep the quotes)
  grai deny NAME read NAME      take it back, or make an exception to '*'
  grai allow NAME run           let an agent run commands, in a sandbox without network
  grai allow NAME web           let an agent ask to open web pages
  grai access                   show who may read what

PLACE is a drive's name, its USB port, or "computer". If two agents have the
same name, write NAME@PLACE. Put names with spaces in quotes.

Models
  grai models                   list them
  grai get [NAME]               download one from the list
  grai get hf:OWNER/REPO[:Q4_K_M]     from Hugging Face, into its shared cache
  grai get ollama:NAME[:TAG]          from Ollama's library, into Ollama's store
  grai engine [KIND]            download or update the engine: vulkan, cuda, rocm or cpu
  grai stop                     stop the background process and free the memory
`

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if err := run(cmd, args); err != nil {
		fmt.Fprintln(os.Stderr, "grai:", err)
		os.Exit(1)
	}
}

func run(cmd string, args []string) error {
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println("grai", version)
		return nil
	case "serve":
		return serve()
	case "stop":
		if c, ok := running(); ok {
			return c.post("quit", Request{}, nil)
		}
		return nil
	case "install":
		return installSelf()
	case "", "window", "start", "setup", "say", "new", "agents", "folder", "models", "get", "engine",
		"move", "copy", "edit", "give", "files", "keep", "backup", "backups", "restore", "remove", "allow", "deny", "access":
	default:
		return fmt.Errorf("there is no command %q. Try: grai help", cmd)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	text := strings.Join(args, " ")
	switch cmd {
	case "":
		return chat(c)
	case "window":
		return c.post("window", Request{Env: desktopEnv()}, nil)
	case "start":
		return nil // connecting has started it
	case "setup":
		return setup(c)
	case "say":
		return say(c, text)
	case "new":
		return newAgent(c, args)
	case "move", "copy", "edit", "give", "files", "keep", "backup", "backups", "restore", "remove", "allow", "deny", "access":
		return manage(c, cmd, args)
	case "agents":
		v, err := settled(c)
		if err == nil {
			listAgents(v)
		}
		return err
	case "folder":
		p, err := filepath.Abs(text)
		if err != nil {
			return err
		}
		return c.post("folder", Request{Text: p}, nil)
	case "models":
		if err := c.post("reload", Request{}, nil); err != nil {
			return err
		}
		v, err := c.state()
		if err == nil {
			listModels(v)
		}
		return err
	case "get":
		if text == "" {
			v, err := c.state()
			if err != nil {
				return err
			}
			for _, s := range v.Suggest {
				if s.Best {
					text = s.Name
				}
			}
			fmt.Printf("%s suits this computer.\n", text)
		}
		return wait(c, "model", "get", Request{Name: text})
	case "engine":
		return wait(c, "engine", "engine", Request{Name: text})
	}
	return nil
}

// wait starts a download and shows its progress.
func wait(c Client, kind, path string, q Request) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	ev, err := c.events(ctx)
	if err != nil {
		return err
	}
	if err := c.post(path, q, nil); err != nil {
		return err
	}
	for e := range ev {
		if e.Name != kind {
			continue
		}
		switch e.Type {
		case "progress":
			if e.Total > 0 {
				fmt.Printf("\r\033[K%s: %s of %s (%d%%)", e.Text, human(e.Done), human(e.Total), e.Done*100/e.Total)
			}
		case "failed":
			fmt.Println()
			return bad(e.Text)
		case "ready":
			fmt.Printf("\r\033[K%s is ready.\n", e.Text)
			return nil
		}
	}
	fmt.Println("\nThe download goes on in the background.")
	return nil
}

func yes(in *bufio.Reader, q string) bool {
	fmt.Print(q + " [Y/n] ")
	s, err := in.ReadString('\n')
	s = strings.ToLower(strings.TrimSpace(s))
	return err == nil && (s == "" || strings.HasPrefix(s, "y") || strings.HasPrefix(s, "j"))
}

// installSelf puts this program in its place and ends the older one.
func installSelf() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	to := installedAt()
	if a, err := os.Stat(self); err == nil {
		if b, err := os.Stat(to); err == nil && os.SameFile(a, b) {
			return bad("this is the installed grai already. Run it from the folder of the new version, for example: ./grai/grai install")
		}
	}
	if to, err = install(self); err != nil {
		return err
	}
	if c, ok := running(); ok {
		c.post("quit", Request{}, nil)
	}
	fmt.Println("Installed grai", version, "as", to)
	if !inPath(to) {
		fmt.Println("Your terminal doesn't look there yet. A new terminal, or logging in again, often fixes that.")
	}
	return nil
}

func setup(c Client) error {
	in := bufio.NewReader(os.Stdin)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if !inPath(self) && yes(in, "Copy grai to "+installPlace+", so that it stays in one place?") {
		if self, err = install(self); err != nil {
			return err
		}
		if !inPath(self) {
			fmt.Println("Your terminal doesn't look in " + installPlace + " yet. A new terminal, or logging in again, often fixes that.")
		}
	}
	v, err := settled(c)
	if err != nil {
		return err
	}
	if !v.Engine {
		fmt.Println("grai runs models with llama.cpp, fetched from that project's own releases.")
		if yes(in, "Download it now?") {
			if err := wait(c, "engine", "engine", Request{}); err != nil {
				return err
			}
			v, _ = c.state()
		}
	}
	for _, g := range v.GPUs {
		fmt.Printf("Graphics card: %s, %d GB\n", g.Name, (g.MB+512)/1024)
	}
	if v.Engine && len(v.GPUs) == 0 {
		fmt.Println("No graphics card found, so models run on the processor. If you have one, install its Vulkan driver.")
	}
	if len(v.Models) == 0 {
		for _, s := range v.Suggest {
			if s.Best && yes(in, fmt.Sprintf("Download %s (%.1f GB), which suits this computer?", s.Name, s.GB)) {
				if err := wait(c, "model", "get", Request{Name: s.Name}); err != nil {
					return err
				}
			}
		}
	} else {
		fmt.Printf("Models found: %d. See them with: grai models\n", len(v.Models))
	}
	if len(desktopEnv()) > 0 || hasDesktop(nil) {
		if gnome() {
			if yes(in, "Use Super+G to open and close the window?") {
				if err := setHotkey(self); err != nil {
					fmt.Println("That didn't work:", err)
				}
			}
		} else {
			fmt.Println(hotkeyHelp(self))
		}
		if yes(in, "Add grai to the applications menu?") {
			if err := setLauncher(self); err != nil {
				return err
			}
		}
		if yes(in, "Start grai when you log in, so that it notices your drives?") {
			if err := setAutostart(self); err != nil {
				return err
			}
		}
	}
	fmt.Println("Done. Plug in a drive, or make an agent with: grai new NAME")
	return nil
}
