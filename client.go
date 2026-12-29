package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Client talks to the background process.
type Client struct{ Runtime }

func (c Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	js, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, method, c.URL+"/api/"+path, bytes.NewReader(js))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	return (&http.Client{Transport: &http.Transport{}}).Do(req)
}

func (c Client) post(path string, q Request, out any) error {
	res, err := c.do(context.Background(), "POST", path, q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(res.Body).Decode(&e)
		return errors.New(e.Error)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

func (c Client) state() (v View, err error) {
	res, err := c.do(context.Background(), "GET", "state", nil)
	if err != nil {
		return v, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return v, errors.New("grai's background process doesn't recognise this command")
	}
	return v, json.NewDecoder(res.Body).Decode(&v)
}

func (c Client) events(ctx context.Context) (<-chan Event, error) {
	res, err := c.do(ctx, "GET", "events", nil)
	if err != nil {
		return nil, err
	}
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var e Event
				if json.Unmarshal([]byte(d), &e) == nil {
					select {
					case ch <- e:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return ch, nil
}

func running() (Client, bool) {
	var c Client
	if loadJSON(runtimeFile(), &c.Runtime) != nil {
		return c, false
	}
	_, err := c.state()
	return c, err == nil
}

// connect finds the background process or starts it.
func connect() (Client, error) {
	c, ok := running()
	if ok && c.Version == version {
		return c, nil
	}
	if ok { // grai was updated
		c.post("quit", Request{}, nil)
		time.Sleep(500 * time.Millisecond)
	}
	self, err := os.Executable()
	if err != nil {
		return c, err
	}
	cmd := exec.Command(self, "serve")
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return c, err
	}
	go cmd.Wait()
	for range 100 {
		time.Sleep(50 * time.Millisecond)
		if c, ok := running(); ok {
			return c, nil
		}
	}
	return c, errors.New("grai's background process didn't start. Run this to see why: grai serve")
}

// give copies a file to an agent.
func (c Client) give(id, file string, keep bool) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("only single files can be given. Pack a folder first, for example with tar")
	}
	req, err := http.NewRequest("POST", c.URL+"/api/upload", f)
	if err != nil {
		return err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-Agent", url.PathEscape(id))
	req.Header.Set("X-File", url.PathEscape(filepath.Base(file)))
	if keep {
		req.Header.Set("X-Keep", "1")
	}
	res, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(res.Body).Decode(&e)
		return errors.New(e.Error)
	}
	return nil
}
