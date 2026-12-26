package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Facts are Markdown list items with a colon, and headings group them:
//
//	# database
//	- k: v
//
// The address of this one is database:k. Deeper headings add steps, as in
// anna:garden:status. The headings may be left out while the name is unique.

type fact struct {
	line  int
	path  []string // the headings above it, outermost first
	name  string
	value string
}

type heading struct {
	line, level int
	path        []string // with its own title last
}

var (
	factRe    = regexp.MustCompile(`^\s*[-*+]\s+([^:]+):(.*)$`)
	headingRe = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.+?)\s*#*\s*$`)
	unmark    = strings.NewReplacer("*", "", "_", " ", "`", "", ":", "")
)

// plain makes names comparable: case and emphasis don't matter.
func plain(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(unmark.Replace(s)), " "))
}

func parseFacts(text string) (fs []fact, hs []heading) {
	var above []heading
	code := false
	for i, l := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			code = !code
			continue
		}
		if code {
			continue
		}
		var path []string
		if m := headingRe.FindStringSubmatch(l); m != nil {
			for len(above) > 0 && above[len(above)-1].level >= len(m[1]) {
				above = above[:len(above)-1]
			}
			if n := len(above); n > 0 {
				path = append(path, above[n-1].path...)
			}
			h := heading{i, len(m[1]), append(path, plain(m[2]))}
			above, hs = append(above, h), append(hs, h)
			continue
		}
		if m := factRe.FindStringSubmatch(l); m != nil {
			if n := len(above); n > 0 {
				path = above[n-1].path
			}
			fs = append(fs, fact{i, path, plain(m[1]), strings.TrimSpace(strings.TrimLeft(m[2], "*_` "))})
		}
	}
	return
}

func splitAddress(s string) (path []string, name string) {
	for _, p := range strings.Split(s, ":") {
		if p = plain(p); p != "" {
			path = append(path, p)
		}
	}
	if len(path) == 0 {
		return nil, ""
	}
	return path[:len(path)-1], path[len(path)-1]
}

func hasSuffix(path, end []string) bool {
	if len(end) > len(path) {
		return false
	}
	for i := range end {
		if path[len(path)-len(end)+i] != end[i] {
			return false
		}
	}
	return true
}

// within says whether the steps all occur in the path, in this order.
func within(path, steps []string) bool {
	for _, p := range path {
		if len(steps) > 0 && p == steps[0] {
			steps = steps[1:]
		}
	}
	return len(steps) == 0
}

// lookup finds the fact with an address. An exact match wins: directly under
// the last heading named, or above all headings if none is named. It returns
// nil if there is none, and an error if several fit equally well.
func lookup(text, address string) (*fact, error) {
	path, name := splitAddress(address)
	fs, _ := parseFacts(text)
	var exact, loose []fact
	for _, f := range fs {
		if f.name != name || !within(f.path, path) {
			continue
		}
		loose = append(loose, f)
		if len(path) == 0 && len(f.path) == 0 || len(path) > 0 && hasSuffix(f.path, path) {
			exact = append(exact, f)
		}
	}
	got := exact
	if len(got) == 0 {
		got = loose
	}
	switch len(got) {
	case 0:
		return nil, nil
	case 1:
		return &got[0], nil
	}
	var all []string
	for _, f := range got {
		all = append(all, strings.Join(append(append([]string{}, f.path...), f.name), ":"))
	}
	return nil, fmt.Errorf("there are several: %s. Say which one", strings.Join(all, ", "))
}

// setFact replaces a fact where it stands, or adds it: under the headings in
// its address, which are made if they are missing, or above all headings.
// It also returns the line it wrote and the one that was there.
func setFact(text, address, value, day string) (after, line, was string, err error) {
	var steps []string
	for _, p := range strings.Split(address, ":") {
		if p = strings.Trim(strings.Join(strings.Fields(p), " "), "-*#` "); p != "" {
			steps = append(steps, p)
		}
	}
	if len(steps) == 0 || value == "" {
		return text, "", "", errors.New("a fact needs a name and a value")
	}
	if len(steps) > 4 {
		return text, "", "", errors.New("that address has too many parts")
	}
	name := steps[len(steps)-1]
	line = "- " + name + ": " + value + " (" + day + ")"
	f, err := lookup(text, address)
	if err != nil {
		return text, "", "", err
	}
	ls := strings.Split(strings.TrimRight(text, "\n "), "\n")
	if f != nil {
		was = ls[f.line]
		if f.value == value || strings.HasPrefix(f.value, value+" (") {
			return text, was, was, nil // known already
		}
		line = was[:len(was)-len(strings.TrimLeft(was, " \t"))] + line
		ls[f.line] = line
		return strings.Join(ls, "\n") + "\n", line, was, nil
	}
	path, _ := splitAddress(address)
	_, hs := parseFacts(text)
	at, level, missing := -1, 0, steps[:len(steps)-1]
	for n := len(path); n > 0 && at < 0; n-- { // the deepest heading that exists
		for _, h := range hs {
			if hasSuffix(h.path, path[:n]) {
				at, level, missing = h.line, h.level, steps[n:len(steps)-1]
				break
			}
		}
	}
	end := len(ls) // where the text under that heading stops
	if at >= 0 || len(path) == 0 {
		for _, h := range hs {
			if h.line > at {
				end = h.line
				break
			}
		}
	}
	head, tail := ls[:end:end], ls[end:]
	for len(head) > 0 && strings.TrimSpace(head[len(head)-1]) == "" {
		head = head[:len(head)-1]
	}
	for _, m := range missing {
		level = min(level+1, 6)
		if len(head) > 0 {
			head = append(head, "")
		}
		head = append(head, strings.Repeat("#", level)+" "+m)
	}
	head = append(head, line)
	if len(tail) > 0 {
		head = append(append(head, ""), tail...)
	}
	return strings.TrimLeft(strings.Join(head, "\n"), "\n") + "\n", line, "", nil
}
