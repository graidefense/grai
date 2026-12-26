package main

import (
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
	Source string `json:"source"` // grai, ollama or server
	path   string
}

// Suggestion is a model that grai can fetch by a short name. Any other GGUF
// repository on Hugging Face works too: grai get owner/repo[:Q4_K_M]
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

// localModels finds models in grai's folder and those Ollama already has.
func localModels() []Model {
	var out []Model
	add := func(name, p, source string) {
		if st, err := os.Stat(p); err == nil && isGGUF(p) {
			out = append(out, Model{name, st.Size(), source, p})
		}
	}
	filepath.WalkDir(modelDir(), func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(p, ".gguf") {
			return nil
		}
		name := strings.TrimSuffix(filepath.Base(p), ".gguf")
		if m := splitRe.FindStringSubmatch(name); m != nil {
			if m[1] != "00001" {
				return nil
			}
			name = filepath.Base(filepath.Dir(p)) // models/<name>/<parts>
		}
		if !extraFile.MatchString(name) {
			add(name, p, "grai")
		}
		return nil
	})
	home, _ := os.UserHomeDir()
	for _, base := range []string{os.Getenv("OLLAMA_MODELS"), filepath.Join(home, ".ollama/models"), "/usr/share/ollama/.ollama/models", "/var/lib/ollama/models"} {
		if base == "" {
			continue
		}
		man := filepath.Join(base, "manifests")
		found := false
		filepath.WalkDir(man, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			var m struct {
				Layers []struct{ MediaType, Digest string }
			}
			if loadJSON(p, &m) != nil {
				return nil
			}
			rel, _ := filepath.Rel(man, p)
			name := strings.TrimPrefix(strings.TrimPrefix(filepath.ToSlash(rel), "registry.ollama.ai/"), "library/")
			name = path.Dir(name) + ":" + path.Base(name)
			for _, l := range m.Layers {
				if l.MediaType == "application/vnd.ollama.image.model" && !strings.Contains(name, "embed") {
					add(name, filepath.Join(base, "blobs", strings.ReplaceAll(filepath.Base(l.Digest), ":", "-")), "ollama")
					found = true
				}
			}
			return nil
		})
		if found {
			break
		}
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

func findModel(ms []Model, name string) (Model, bool) {
	norm := func(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ":latest") }
	for _, m := range ms {
		if norm(m.Name) == norm(name) {
			return m, true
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
func getModel(ctx context.Context, spec string, progress func(done, total int64)) (string, error) {
	repo, quant, name := spec, "", ""
	for _, s := range catalog {
		if strings.EqualFold(s.Name, spec) {
			repo, quant, name = s.Repo, s.Quant, s.Name
		}
	}
	if name == "" {
		repo = strings.TrimPrefix(strings.TrimPrefix(repo, "https://huggingface.co/"), "hf.co/")
		repo, quant, _ = strings.Cut(repo, ":")
	}
	if !repoRe.MatchString(repo) {
		return "", fmt.Errorf("%q is not a model grai knows. Use a name from `grai models`, or owner/repo from Hugging Face", spec)
	}
	var tree []hfFile
	if err := getJSON(ctx, hfBase()+"/api/models/"+repo+"/tree/main?recursive=true", &tree); err != nil {
		return "", err
	}
	files, err := pickFiles(tree, quant)
	if err != nil {
		return "", err
	}
	dest := modelDir()
	if name == "" {
		name = strings.ToLower(splitRe.ReplaceAllString(strings.TrimSuffix(path.Base(files[0].Path), ".gguf"), ""))
	}
	var total, done int64
	for _, f := range files {
		total += f.Size
	}
	if err := room(dest, total); err != nil {
		return "", err
	}
	for _, f := range files {
		out := filepath.Join(dest, name+".gguf")
		if len(files) > 1 {
			out = filepath.Join(dest, name, path.Base(f.Path))
		}
		if len(f.LFS.OID) != 64 {
			return "", errors.New("the repository lists no checksum for this file")
		}
		u := hfBase() + "/" + repo + "/resolve/main/" + (&url.URL{Path: f.Path}).EscapedPath()
		if err := download(ctx, u, out, f.LFS.OID, func(n int64) { progress(done+n, total) }); err != nil {
			return "", err
		}
		done += f.Size
	}
	return name, nil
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
