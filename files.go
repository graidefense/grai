package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"graidefense.com/grai/geist"
)

// Each agent has a temporary folder on this computer: /work in the sandbox.
// Files that the user drops into the window are copied there, and commands
// leave their results there. It is never on the agent's drive, so files can
// be large, and it is emptied when the agent leaves, when the conversation is
// emptied, and when grai stops.

type FileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	at   time.Time
}

func filesDir() string { return filepath.Join(dir("XDG_CACHE_HOME", ".cache"), "files") }

func workDir(id string) string { return filepath.Join(filesDir(), hash("work", id)[:16]) }

// wipe removes a folder, also when a command took away its own permissions.
func wipe(d string) {
	if os.RemoveAll(d) == nil {
		return
	}
	filepath.WalkDir(d, func(p string, e fs.DirEntry, _ error) error {
		if e != nil && e.IsDir() {
			os.Chmod(p, 0o700)
		}
		return nil
	})
	os.RemoveAll(d)
}

func openWork(id string) (*os.Root, error) {
	d := workDir(id)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(d)
}

// workFiles lists the ordinary files at the top of the folder.
func workFiles(id string) []FileInfo {
	out := []FileInfo{}
	ents, _ := os.ReadDir(workDir(id))
	for _, e := range ents {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, FileInfo{e.Name(), i.Size(), i.ModTime()})
		}
		if len(out) == 200 {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out
}

func filesText(id string) string {
	fs := workFiles(id)
	if len(fs) == 0 {
		return "\n\n/work is empty."
	}
	s := "\n\nIn /work now, the newest first:"
	for i, f := range fs {
		if i == 40 {
			s += fmt.Sprintf("\nand %d more", len(fs)-i)
			break
		}
		s += "\n" + clip(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, f.Name), 120) + " (" + human(f.Size) + ")"
	}
	return s + "\nFiles can be large. Look at a part of them first, for example with head."
}

// addFile copies a file into an agent's folder, however large it is.
func (a *App) addFile(id, name string, size int64, r io.Reader) (FileInfo, error) {
	var none FileInfo
	a.mu.Lock()
	in := a.agents[id]
	ok := in != nil && in.Status == "allowed"
	a.mu.Unlock()
	if !ok {
		return none, errNoAgent
	}
	name = strings.TrimLeft(geist.SafeName(filepath.Base(name)), "-")
	if name == "" || len(name) > 200 {
		name = "file"
	}
	w, err := openWork(id)
	if err != nil {
		return none, err
	}
	defer w.Close()
	if err := room(workDir(id), size); err != nil {
		return none, err
	}
	// Until it is complete the file has a name that nobody is shown.
	part := ".part-" + rand.Text()
	f, err := w.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return none, err
	}
	defer w.Remove(part)
	n, err := io.CopyBuffer(struct{ io.Writer }{f}, r, make([]byte, 1<<20))
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && size >= 0 && n != size {
		err = errors.New("the file didn't arrive completely")
	}
	if geist.IsFull(err) {
		err = errors.New("there isn't enough space on this computer")
	}
	if err != nil {
		return none, err
	}
	a.mu.Lock()
	_, still := a.agents[id]
	a.mu.Unlock()
	if !still {
		wipe(workDir(id))
		return none, errNoAgent
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ { // a file that is there already stays
		if _, e := w.Lstat(name); errors.Is(e, fs.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
	if err := w.Rename(part, name); err != nil {
		return none, err
	}
	a.emit(Event{Type: "state"})
	return FileInfo{Name: name, Size: n}, nil
}

func (a *App) removeFile(id, name string) error {
	w, err := openWork(id)
	if err != nil {
		return err
	}
	defer w.Close()
	err = w.Remove(name)
	a.emit(Event{Type: "state"})
	return err
}

// upload takes a file from the window or the command line. The body is the
// file itself, so it never has to fit into memory.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	name, _ := url.PathUnescape(r.Header.Get("X-File"))
	id, _ := url.PathUnescape(r.Header.Get("X-Agent"))
	add := s.app.addFile
	if r.Header.Get("X-Keep") != "" {
		add = s.app.keepUpload
	}
	f, err := add(id, name, r.ContentLength, r.Body)
	if err != nil {
		fail(w, 409, err)
		return
	}
	reply(w, f)
}

// openFile opens a file in /work, or one that the agent keeps in mem/.
func (a *App) openFile(id, name string, kept bool) (f *os.File, err error) {
	if kept {
		err = a.with(id, func(_ AgentInfo, ag *geist.Agent) (err error) { f, err = ag.OpenMem(name); return })
		return
	}
	d, err := openWork(id)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if st, err := d.Lstat(name); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, geist.ErrName
	}
	return d.OpenFile(name, os.O_RDONLY|noFollow, 0)
}

// download sends a file out once for each ticket, because a link in a page
// can't carry the token.
func (s *server) download(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	t, ok := s.files[r.PathValue("ticket")]
	delete(s.files, r.PathValue("ticket"))
	s.mu.Unlock()
	if !ok {
		http.Error(w, "This link has expired.", 403)
		return
	}
	f, err := s.app.openFile(t[0], t[1], t[2] == "kept")
	if err != nil {
		http.Error(w, "The file is gone.", 404)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "The file can't be read.", 404)
		return
	}
	// Always as a download: a page that an agent wrote must not run here.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(path.Base(t[1])))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeContent(w, r, "", st.ModTime(), f)
}
