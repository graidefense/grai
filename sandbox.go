package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"graidefense.com/grai/geist"
)

// An agent that may run commands runs them in a sandbox: bubblewrap, the
// program that Flatpak uses, started as a separate program. Inside there is
// no network, and nothing of the computer but its installed programs. The
// agent sees its memory (read only), the memory of agents it may read, and a
// temporary folder, /work, which is the only place it can write to.
//
// The network stays out on purpose. A sandbox protects the computer, not the
// agent's memory: with a network, one command could send all of it away.

const (
	runOutput = 8 << 10
)

var runTime = 60 * time.Second // a test shortens it

// isolation builds the options that don't depend on the agent.
func isolation() []string {
	a := []string{"--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
		"--setenv", "PATH", "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "--setenv", "HOME", "/work", "--setenv", "LANG", "C.UTF-8",
		"--ro-bind", "/usr", "/usr"}
	for _, d := range []string{"/bin", "/sbin", "/lib", "/lib32", "/lib64"} {
		if to, err := os.Readlink(d); err == nil {
			a = append(a, "--symlink", to, d)
		} else if exists(d) {
			a = append(a, "--ro-bind", d, d)
		}
	}
	return append(a, "--ro-bind-try", "/etc/alternatives", "/etc/alternatives", "--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache",
		"--proc", "/proc", "--dev", "/dev", "--size", "67108864", "--tmpfs", "/tmp")
}

// limits keeps a runaway command from bringing the computer down.
func limits(maxFile int64) []string {
	return []string{"/usr/bin/prlimit", "--as=2147483648", "--nproc=128", "--nofile=256", "--core=0",
		"--cpu=" + strconv.Itoa(int(runTime.Seconds())), "--fsize=" + strconv.FormatInt(maxFile, 10), "--"}
}

var sandboxCheck struct {
	sync.Mutex
	at    time.Time
	why   string
	extra []string
}

// sandbox says why commands can't be run here, or nothing if they can. It
// finds out by trying.
func sandbox() string {
	if runtime.GOOS != "linux" {
		return "Commands work only on Linux for now, because the sandbox is made by the Linux kernel."
	}
	c := &sandboxCheck
	c.Lock()
	defer c.Unlock()
	if !c.at.IsZero() && (c.why == "" || time.Since(c.at) < 10*time.Second) {
		return c.why
	}
	c.at = time.Now()
	if _, err := exec.LookPath("bwrap"); err != nil {
		c.why = "The program bubblewrap isn't installed. On Debian and Ubuntu: sudo apt install bubblewrap. On Fedora: sudo dnf install bubblewrap. On Arch: sudo pacman -S bubblewrap."
		return c.why
	}
	if !exists("/usr/bin/prlimit") {
		c.why = "The program prlimit, a part of util-linux, isn't in /usr/bin."
		return c.why
	}
	var out []byte
	var err error
	// Newer versions can also forbid sandboxes within the sandbox.
	for _, extra := range [][]string{{"--unshare-user", "--disable-userns"}, nil} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		args := append(append(isolation(), extra...), "--")
		out, err = exec.CommandContext(ctx, "bwrap", append(append(args, limits(1<<20)...), "/bin/sh", "-c", "true")...).CombinedOutput()
		cancel()
		if err == nil {
			c.why, c.extra = "", extra
			return ""
		}
	}
	c.why = "This system doesn't let bubblewrap make a sandbox: " + clip(strings.TrimSpace(string(out)), 200)
	if b, _ := os.ReadFile("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"); strings.TrimSpace(string(b)) == "1" {
		c.why += ". Ubuntu 24.04 blocks it until you add a rule for it. docs/sandbox.md has the commands."
	}
	return c.why
}

// capped keeps the beginning of a long output and counts the rest.
type capped struct {
	b    bytes.Buffer
	more int
}

func (c *capped) Write(p []byte) (int, error) {
	n := min(len(p), runOutput-c.b.Len())
	c.b.Write(p[:n])
	c.more += len(p) - n
	return len(p), nil
}

// mayRun says whether an agent may run commands. The caller holds a.mu.
func (a *App) mayRun(in *AgentInfo) bool {
	return in != nil && in.Status == "allowed" && a.st.Access[in.key].Run
}

// run carries out one command for an agent and returns what it printed.
func (a *App) run(ctx context.Context, id, command string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" || strings.ContainsRune(command, 0) || len(command) > 8000 {
		return "", errors.New("there is no usable command")
	}
	a.mu.Lock()
	in := a.agents[id]
	ok := a.mayRun(in)
	type other struct{ id, name string }
	var others []other
	for _, x := range a.sorted() {
		if a.mayRead(in, x) {
			others = append(others, other{x.ID, a.handle(x)})
		}
	}
	a.mu.Unlock()
	if !ok {
		return "", errors.New("this agent may not run commands")
	}
	if why := sandbox(); why != "" {
		return "", errors.New(why)
	}
	args := append(isolation(), sandboxCheck.extra...)
	maxFile := int64(4 << 30)
	w, err := openWork(id)
	if err != nil {
		return "", err
	}
	w.Close()
	if free, _, ok := diskSpace(workDir(id)); ok {
		maxFile = min(maxFile, free/4)
	}
	err = a.with(id, func(x AgentInfo, ag *geist.Agent) error {
		if fingerprint(ag) != x.print {
			return errors.New("the agent's instructions have changed")
		}
		mem, err := ag.MemDir()
		if err != nil {
			return err
		}
		args = append(args, "--ro-bind", mem, "/mem", "--bind", workDir(id), "/work", "--chdir", "/work")
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, o := range others {
		a.with(o.id, func(x AgentInfo, ag *geist.Agent) error {
			if fingerprint(ag) != x.print {
				return nil
			}
			if d, err := ag.MemDir(); err == nil {
				args = append(args, "--ro-bind", d, "/others/"+o.name)
				a.saw(o.id)
			}
			return nil
		})
	}
	args = append(append(append(args, "--"), limits(maxFile)...), "/bin/sh", "-c", command)
	end := a.begin(id, command)
	ctx, cancel := context.WithTimeout(ctx, runTime)
	defer cancel()
	var out capped
	c := exec.CommandContext(ctx, "bwrap", args...)
	c.Stdout, c.Stderr, c.Env = &out, &out, []string{"PATH=/usr/bin:/bin"}
	child(c)
	c.WaitDelay = 2 * time.Second
	err = c.Run()
	a.emit(Event{Type: "state"}) // there may be new files
	s := strings.ToValidUTF8(out.b.String(), "\ufffd")
	if out.more > 0 {
		s += fmt.Sprintf("\n(%d more bytes were cut off)", out.more)
	}
	var exit *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		s += "\n(stopped after " + runTime.String() + ")"
	case errors.As(err, &exit):
		s += fmt.Sprintf("\n(exit status %d)", exit.ExitCode())
	case err != nil:
		end(err.Error(), false)
		return "", err
	}
	if strings.TrimSpace(s) == "" {
		s = "(no output)"
	}
	end(s, err == nil)
	return s, nil
}

// saw notes that an agent's text has reached a model by way of another agent.
func (a *App) saw(id string) {
	a.mu.Lock()
	if a.ollamaSeen != nil {
		a.ollamaSeen[id] = true
	}
	a.mu.Unlock()
	a.engine.Saw(id)
}

// setRun allows an agent to run commands, or takes it back.
func (a *App) setRun(id string, yes bool) error {
	if yes {
		if why := sandbox(); why != "" {
			return errors.New(why)
		}
	}
	a.mu.Lock()
	defer a.emit(Event{Type: "state"})
	defer a.mu.Unlock()
	in := a.agents[id]
	if in == nil {
		return errNoAgent
	}
	if in.Status != "allowed" {
		return fmt.Errorf("%s isn't allowed on this computer yet", in.Title)
	}
	r := a.st.Access[in.key]
	r.Run = yes
	a.setRule(in.key, r)
	a.st.save()
	return nil
}

const runHelp = `

You may run commands with run_command. They run in a sandbox on PERSON's computer, in a shell with its usual programs. There is no network. /work is your folder for files. PERSON can add files to it and take results from it. It is temporary, so remember what matters. /mem holds your memory, read only: use remember to change it, and save_file to keep a file from /work there. /tmp is emptied after each command. Always work on the files themselves. Never type their content into a command, and never state a number or a result that no command gave you.`
