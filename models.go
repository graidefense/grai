package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Model is something this computer can run now.
type Model struct {
	Name   string `json:"name"`
	Size   int64  `json:"size,omitempty"`
	Source string `json:"source"` // hf, ollama, folder or server
	path   string
}

// Models are kept where their own tools keep them, so that nothing is stored
// twice: hf: models in the Hugging Face cache, which llama.cpp and others use
// too, and ollama: models in Ollama's store. A folder takes loose files.
//
// Suggestion is a model with a short name. All of these can call tools.
type Suggestion struct {
	Name  string  `json:"name"`
	Repo  string  `json:"repo"`
	Quant string  `json:"-"`
	GB    float64 `json:"gb"`
	Needs int     `json:"-"` // GB of graphics memory, or ordinary memory without a GPU
	About string  `json:"about"`
	Best  bool    `json:"best"`
}

var catalog = []Suggestion{
	{Name: "gemma4:e2b", Repo: "ggml-org/gemma-4-E2B-it-GGUF", GB: 3, Needs: 0, About: "for small computers"},
	{Name: "gemma4:e4b", Repo: "ggml-org/gemma-4-E4B-it-GGUF", Quant: "Q4_0", GB: 4.6, Needs: 7, About: "for laptops and 8 GB graphics cards"},
	{Name: "gemma4:12b", Repo: "ggml-org/gemma-4-12B-it-GGUF", Quant: "Q4_0", GB: 7.2, Needs: 11, About: "for 12 GB graphics cards"},
	{Name: "qwen3.8:27b", Repo: "ggml-org/Qwen3.8-27B-GGUF", Quant: "Q4_K_M", GB: 19.4, Needs: 23, About: "for 24 GB graphics cards"},
}

// suggestions marks the largest model that suits this computer.
func suggestions(gpus []GPU) []Suggestion {
	mem := 0
	for _, g := range gpus {
		mem = max(mem, g.MB/1000)
	}
	if mem == 0 { // without a GPU a large model fits but is too slow to enjoy
		var si syscall.Sysinfo_t
		syscall.Sysinfo(&si)
		mem = min(int(uint64(si.Totalram)*uint64(si.Unit)>>30)/2, 8)
	}
	out := append([]Suggestion(nil), catalog...)
	best := 0
	for i, s := range out {
		if s.Needs <= mem {
			best = i
		}
	}
	out[best].Best = true
	return out
}

func modelDir() string {
	d := filepath.Join(dataDir(), "models")
	os.MkdirAll(d, 0o755)
	return d
}

var splitRe = regexp.MustCompile(`-(\d{5})-of-\d{5}$`)

// hfCache follows the same rules as Hugging Face's own tools.
func hfCache() string {
	for _, v := range [][2]string{{"HF_HUB_CACHE", ""}, {"HUGGINGFACE_HUB_CACHE", ""}, {"HF_HOME", "hub"}, {"XDG_CACHE_HOME", "huggingface/hub"}} {
		if d := os.Getenv(v[0]); d != "" {
			return filepath.Join(d, v[1])
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache/huggingface/hub")
}

// ollamaDir is where this user's own Ollama keeps models.
func ollamaDir() string {
	if d := os.Getenv("OLLAMA_MODELS"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ollama/models")
}

var quantRe = regexp.MustCompile(`(?i)[-._]((?:UD-)?(?:I?Q\d\w*|BF16|F16|F32))$`)

// hfName is what a cached file is called: a short name if it has one.
func hfName(repo, file string) string {
	base := splitRe.ReplaceAllString(strings.TrimSuffix(path.Base(file), ".gguf"), "")
	tag := base
	if m := quantRe.FindStringSubmatch(base); m != nil {
		tag = m[1]
	}
	for _, s := range catalog {
		if s.Repo == repo && (s.Quant == "" || strings.EqualFold(s.Quant, tag)) {
			return s.Name
		}
	}
	return "hf:" + repo + ":" + tag
}

// localModels finds what is already on this computer.
func localModels() []Model {
	var out []Model
	seen := map[string]bool{}
	add := func(name, p, source string) {
		if st, err := os.Stat(p); err == nil && !seen[name] && isGGUF(p) {
			seen[name] = true
			out = append(out, Model{name, st.Size(), source, p})
		}
	}
	// part says whether p is a model, or only a later part of one.
	part := func(p string) bool {
		name := strings.TrimSuffix(filepath.Base(p), ".gguf")
		m := splitRe.FindStringSubmatch(name)
		return !strings.HasSuffix(p, ".gguf") || m != nil && m[1] != "00001" || extraFile.MatchString(name)
	}
	repos, _ := os.ReadDir(hfCache())
	for _, r := range repos {
		repo, ok := strings.CutPrefix(r.Name(), "models--")
		if !ok {
			continue
		}
		repo = strings.Replace(repo, "--", "/", 1)
		base := filepath.Join(hfCache(), r.Name())
		var dirs []string
		if b, err := os.ReadFile(filepath.Join(base, "refs/main")); err == nil { // the current version first
			dirs = append(dirs, filepath.Join(base, "snapshots", filepath.Base(strings.TrimSpace(string(b)))))
		}
		for _, d := range append(dirs, filepath.Join(base, "snapshots")) {
			filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
				if err == nil && !e.IsDir() && !part(p) {
					add(hfName(repo, p), p, "hf")
				}
				return nil
			})
		}
	}
	filepath.WalkDir(modelDir(), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && !part(p) {
			add(splitRe.ReplaceAllString(strings.TrimSuffix(filepath.Base(p), ".gguf"), ""), p, "folder")
		}
		return nil
	})
	for _, base := range []string{ollamaDir(), "/usr/share/ollama/.ollama/models", "/var/lib/ollama/models"} {
		man := filepath.Join(base, "manifests")
		filepath.WalkDir(man, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			var m ollamaManifest
			if loadJSON(p, &m) != nil {
				return nil
			}
			rel, _ := filepath.Rel(man, p)
			name := strings.TrimPrefix(strings.TrimPrefix(filepath.ToSlash(rel), "registry.ollama.ai/"), "library/")
			name = path.Dir(name) + ":" + path.Base(name)
			for _, l := range m.Layers {
				if l.MediaType == ggufLayer && !strings.Contains(name, "embed") {
					add("ollama:"+name, filepath.Join(base, "blobs", strings.ReplaceAll(filepath.Base(l.Digest), ":", "-")), "ollama")
				}
			}
			return nil
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func isGGUF(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [4]byte
	_, err = io.ReadFull(f, b[:])
	return err == nil && string(b[:]) == "GGUF"
}

// findModel looks for the exact name first. Without a prefix, "gemma3:12b"
// also finds "ollama:gemma3:12b", so preferences work across computers.
func findModel(ms []Model, name string) (Model, bool) {
	norm := func(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ":latest") }
	bare := func(s string) string { return strings.TrimPrefix(strings.TrimPrefix(norm(s), "ollama:"), "hf:") }
	for _, same := range []func(string) string{norm, bare} {
		for _, m := range ms {
			if name != "" && same(m.Name) == same(name) {
				return m, true
			}
		}
	}
	return Model{}, false
}

type hfFile struct {
	Path string
	Size int64
	LFS  struct{ OID string }
}

var (
	extraFile = regexp.MustCompile(`(?i)^(mmproj|mtp|dflash|draft|eagle)[-_.]|imatrix`)
	repoRe    = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
	quants    = []string{"Q4_K_M", "UD-Q4_K_XL", "Q4_0", "Q4_K_S", "Q5_K_M", "Q6_K", "Q8_0"}
)

func hfBase() string {
	if b := os.Getenv("HF_ENDPOINT"); b != "" {
		return strings.TrimSuffix(b, "/")
	}
	return "https://huggingface.co"
}

// pickFiles chooses one version of the model, which may come in parts.
func pickFiles(all []hfFile, quant string) ([]hfFile, error) {
	var gg []hfFile
	for _, f := range all {
		if strings.HasSuffix(f.Path, ".gguf") && !extraFile.MatchString(path.Base(f.Path)) {
			gg = append(gg, f)
		}
	}
	want := quants
	if quant != "" {
		want = []string{quant}
	}
	for _, q := range want {
		re := regexp.MustCompile(`(?i)(^|[-._/])` + regexp.QuoteMeta(q) + `(-\d{5}-of-\d{5})?\.gguf$`)
		var got []hfFile
		for _, f := range gg {
			if re.MatchString(f.Path) && (q[0] != 'Q' || !strings.Contains(strings.ToUpper(f.Path), "UD-"+q)) {
				got = append(got, f)
			}
		}
		if len(got) > 0 && !splitRe.MatchString(strings.TrimSuffix(got[0].Path, ".gguf")) {
			got = got[:1]
		}
		if len(got) > 0 {
			return got, nil
		}
	}
	if quant == "" && len(gg) == 1 {
		return gg, nil
	}
	return nil, errors.New("no matching GGUF file in that repository")
}

// getModel downloads a model and checks it against the published SHA-256.
// It takes a short name, hf:owner/repo[:QUANT] or ollama:name[:tag].
func getModel(ctx context.Context, spec string, progress func(done, total int64)) (string, error) {
	spec = strings.TrimSpace(spec)
	if name, ok := strings.CutPrefix(spec, "ollama:"); ok {
		return getOllama(ctx, name, progress)
	}
	repo, quant := "", ""
	for _, s := range catalog {
		if strings.EqualFold(s.Name, spec) {
			repo, quant = s.Repo, s.Quant
		}
	}
	if repo == "" {
		repo = spec
		for _, p := range []string{"https://huggingface.co/", "hf.co/", "hf:"} {
			repo = strings.TrimPrefix(repo, p)
		}
		repo, quant, _ = strings.Cut(repo, ":")
	}
	if !repoRe.MatchString(repo) {
		return "", fmt.Errorf("%q isn't one of the suggested models. Say where it comes from: hf:owner/repo or ollama:%s", spec, spec)
	}
	var rev struct{ SHA string }
	if err := getJSON(ctx, hfBase()+"/api/models/"+repo+"/revision/main", &rev); err != nil {
		return "", err
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(rev.SHA) {
		return "", errors.New("the repository gave no version")
	}
	var tree []hfFile
	if err := getJSON(ctx, hfBase()+"/api/models/"+repo+"/tree/"+rev.SHA+"?recursive=true", &tree); err != nil {
		return "", err
	}
	files, err := pickFiles(tree, quant)
	if err != nil {
		return "", err
	}
	base := filepath.Join(hfCache(), "models--"+strings.ReplaceAll(repo, "/", "--"))
	snap := filepath.Join(base, "snapshots", rev.SHA)
	for _, d := range []string{filepath.Join(base, "blobs"), filepath.Join(base, "refs"), snap} {
		if err := mkdir(d); err != nil {
			return "", err
		}
	}
	var total, done int64
	for _, f := range files {
		total += f.Size
		if !hexRe.MatchString(f.LFS.OID) || !filepath.IsLocal(f.Path) {
			return "", errors.New("the repository lists no checksum for this file")
		}
	}
	if err := room(base, total); err != nil {
		return "", err
	}
	for _, f := range files {
		blob, link := filepath.Join(base, "blobs", f.LFS.OID), filepath.Join(snap, f.Path)
		u := hfBase() + "/" + repo + "/resolve/" + rev.SHA + "/" + (&url.URL{Path: f.Path}).EscapedPath()
		if err := download(ctx, u, blob, f.LFS.OID, func(n int64) { progress(done+n, total) }); err != nil {
			return "", err
		}
		mkdir(filepath.Dir(link))
		if !exists(link) {
			rel, _ := filepath.Rel(filepath.Dir(link), blob)
			os.Remove(link)
			if err := os.Symlink(rel, link); err != nil {
				return "", err
			}
		}
		done += f.Size
	}
	if err := os.WriteFile(filepath.Join(base, "refs/main"), []byte(rev.SHA), 0o644); err != nil {
		return "", err
	}
	return hfName(repo, files[0].Path), nil
}

var hexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

const ggufLayer = "application/vnd.ollama.image.model"

type ollamaLayer struct {
	MediaType, Digest string
	Size              int64
}

type ollamaManifest struct {
	Config ollamaLayer
	Layers []ollamaLayer
}

var (
	ollamaRegistry = "https://registry.ollama.ai"
	ollamaLocal    = "http://127.0.0.1:11434"
	ollamaName     = regexp.MustCompile(`^(?:([\w-]+)/)?([\w][\w.-]*?)(?::([\w][\w.-]*))?$`)
)

// getOllama puts a model into Ollama's store. If Ollama is running, it does
// the work itself. If not, grai writes the same files, complete, so that
// Ollama finds the model there later.
func getOllama(ctx context.Context, name string, progress func(done, total int64)) (string, error) {
	m := ollamaName.FindStringSubmatch(name)
	if m == nil {
		return "", fmt.Errorf("%q is not a name from Ollama's library, such as ollama:gemma4:e4b", name)
	}
	ns, model, tag := m[1], m[2], m[3]
	full := "ollama:" + name
	if tag == "" {
		tag = "latest"
		full += ":latest"
	}
	if ok, err := askOllama(ctx, name, progress); err != nil {
		return "", err
	} else if ok {
		if _, found := findModel(localModels(), full); !found {
			return "", errors.New("Ollama has the model now, but grai can't read Ollama's folder. This may help, after logging in again: sudo usermod -aG ollama $USER")
		}
		return full, nil
	}
	if ns == "" {
		ns = "library"
	}
	at := ollamaRegistry + "/v2/" + ns + "/" + model
	res, err := fetch(ctx, at+"/manifests/"+tag, 0)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	var man ollamaManifest
	if err != nil || json.Unmarshal(raw, &man) != nil {
		return "", errors.New("Ollama's library sent something unexpected")
	}
	var total, done int64
	usable := false
	all := append(man.Layers, man.Config)
	for _, l := range all {
		total += l.Size
		usable = usable || l.MediaType == ggufLayer
		if sum, ok := strings.CutPrefix(l.Digest, "sha256:"); !ok || !hexRe.MatchString(sum) {
			return "", errors.New("Ollama's library lists no checksum for this model")
		}
	}
	if !usable {
		return "", errors.New("this model has no GGUF file, so llama.cpp can't run it. It may be on Hugging Face: hf:owner/repo")
	}
	blobs := filepath.Join(ollamaDir(), "blobs")
	if err := mkdir(blobs); err != nil {
		return "", err
	}
	if err := room(blobs, total); err != nil {
		return "", err
	}
	for _, l := range all {
		sum := strings.TrimPrefix(l.Digest, "sha256:")
		if err := download(ctx, at+"/blobs/"+l.Digest, filepath.Join(blobs, "sha256-"+sum), sum, func(n int64) { progress(done+n, total) }); err != nil {
			return "", err
		}
		done += l.Size
	}
	dir := filepath.Join(ollamaDir(), "manifests/registry.ollama.ai", ns, model)
	if err := mkdir(dir); err != nil {
		return "", err
	}
	return full, os.WriteFile(filepath.Join(dir, tag), raw, 0o644)
}

// askOllama lets a running Ollama do the download. It reports false if there
// is none.
func askOllama(ctx context.Context, name string, progress func(done, total int64)) (bool, error) {
	ping, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	res, err := fetch(ping, ollamaURL()+"/api/tags", 0)
	if err != nil {
		return false, nil
	}
	res.Body.Close()
	body, _ := json.Marshal(map[string]any{"model": name})
	req, err := http.NewRequestWithContext(ctx, "POST", ollamaURL()+"/api/pull", bytes.NewReader(body))
	if err != nil {
		return true, err
	}
	res, err = client.Do(req)
	if err != nil {
		return true, err
	}
	defer res.Body.Close()
	sizes, dones := map[string]int64{}, map[string]int64{}
	for d := json.NewDecoder(res.Body); ; {
		var l struct {
			Status, Digest, Error string
			Total, Completed      int64
		}
		if err := d.Decode(&l); err != nil {
			return true, errors.New("Ollama stopped before the download was complete")
		}
		if l.Error != "" {
			return true, errors.New("Ollama: " + l.Error)
		}
		if l.Status == "success" {
			return true, nil
		}
		if l.Total > 0 {
			sizes[l.Digest], dones[l.Digest] = l.Total, l.Completed
			var t, n int64
			for k := range sizes {
				t, n = t+sizes[k], n+dones[k]
			}
			progress(n, t)
		}
	}
}

func room(dir string, need int64) error {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) == nil && int64(st.Bavail)*int64(st.Bsize) < need+(1<<30) {
		return fmt.Errorf("this needs %s of free disk space", human(need+(1<<30)))
	}
	return nil
}

var client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	TLSHandshakeTimeout:   20 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second,
	ForceAttemptHTTP2:     true,
}}

func fetch(ctx context.Context, u string, from int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "grai/"+version)
	if from > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 != 2 {
		res.Body.Close()
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	return res, nil
}

func getJSON(ctx context.Context, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := fetch(ctx, u, 0)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(v)
}

// download resumes where an earlier attempt stopped. The file only gets its
// final name when the checksum matches.
func download(ctx context.Context, u, out, sum string, progress func(int64)) error {
	if _, err := os.Stat(out); err == nil {
		return nil
	}
	os.MkdirAll(filepath.Dir(out), 0o755)
	part := out + ".part"
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n == 0 || hex.EncodeToString(h.Sum(nil)) != sum {
		res, err := fetch(ctx, u, n)
		if err != nil && n > 0 && strings.Contains(err.Error(), "416") {
			os.Remove(part)
			return errors.New("the partial download was damaged and has been removed. Try again")
		} else if err != nil {
			return err
		}
		defer res.Body.Close()
		if n > 0 && res.StatusCode != http.StatusPartialContent {
			f.Seek(0, 0)
			f.Truncate(0)
			h.Reset()
			n = 0
		}
		buf := make([]byte, 1<<20)
		last := time.Time{}
		for {
			k, err := res.Body.Read(buf)
			if k > 0 {
				if _, e := f.Write(buf[:k]); e != nil {
					return e
				}
				h.Write(buf[:k])
				n += int64(k)
				if time.Since(last) > 300*time.Millisecond {
					progress(n)
					last = time.Now()
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("the download stopped: %w. Run it again to continue", err)
			}
		}
		progress(n)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		os.Remove(part)
		return errors.New("the download is damaged: its checksum is wrong. It has been removed")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return os.Rename(part, out)
}

func human(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", (n+1023)>>10)
}
