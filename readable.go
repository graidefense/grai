package main

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
)

// readable turns a web page into plain text for a model: headings, lists and
// tables stay recognisable, menus and scripts go. A link that leads to another
// page gets a number, because whole addresses would take most of the room.
//
// It is a small reader and not a browser. A page that is put together by a
// script has no text for it.

const maxLinks = 400

// Elements that are left out with everything in them.
var dropped = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true, "iframe": true, "object": true,
	"nav": true, "footer": true, "aside": true, "button": true, "select": true, "textarea": true, "dialog": true, "math": true}

var menus = map[string]bool{"nav": true, "footer": true, "aside": true}

// Elements whose content isn't markup, so that only their own end tag counts.
var rawText = map[string]bool{"script": true, "style": true, "textarea": true, "title": true, "iframe": true, "noscript": true}

var block = map[string]string{"p": "\n\n", "div": "\n", "section": "\n\n", "article": "\n\n", "main": "\n\n", "header": "\n", "br": "\n", "hr": "\n\n", "tr": "\n", "table": "\n\n",
	"ul": "\n", "ol": "\n", "dl": "\n", "dt": "\n", "dd": "\n  ", "li": "\n- ", "blockquote": "\n\n", "pre": "\n\n", "figure": "\n\n", "figcaption": "\n", "caption": "\n",
	"h1": "\n\n# ", "h2": "\n\n## ", "h3": "\n\n### ", "h4": "\n\n#### ", "h5": "\n\n#### ", "h6": "\n\n#### "}

// Of these, only the start breaks the line.
var inner = map[string]bool{"tr": true, "li": true, "dt": true, "dd": true}

// tag is one piece of markup.
type tag struct {
	name       string
	end, alone bool
	attr       string
}

// nextTag reads the tag at the start of s and returns its length, or 0 if
// there is none. Quoted values may contain >.
func nextTag(s string) (tag, int) {
	i := 1
	t := tag{}
	if i < len(s) && s[i] == '/' {
		t.end = true
		i++
	}
	j := i
	for j < len(s) && (s[j]|0x20 >= 'a' && s[j]|0x20 <= 'z' || j > i && (s[j] >= '0' && s[j] <= '9' || s[j] == '-' || s[j] == ':')) {
		j++
	}
	if j == i {
		return t, 0
	}
	t.name = strings.ToLower(s[i:j])
	quote := byte(0)
	for k := j; k < len(s); k++ {
		switch c := s[k]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case (c == '"' || c == '\'') && k > j && s[k-1] == '=':
			quote = c
		case c == '>':
			t.attr = s[j:k]
			t.alone = strings.HasSuffix(t.attr, "/")
			return t, k + 1
		}
	}
	return t, len(s) // it never ends, so there is nothing after it
}

var (
	hrefRe   = regexp.MustCompile(`(?is)(?:^|\s)href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	hidden   = regexp.MustCompile(`(?is)(?:^|\s)(?:hidden(?:\s|=|/|$)|aria-hidden\s*=\s*["']?true|style\s*=\s*["'][^"']*display\s*:\s*none)`)
	spaces   = regexp.MustCompile(`[ \t\r\f\x{00a0}]+`)
	lineEnd  = regexp.MustCompile(` *\n *`)
	gaps     = regexp.MustCompile(`\n{3,}`)
	loneDash = regexp.MustCompile(`\n-\n+`)
	empty    = regexp.MustCompile(`(?m)^(?:-|#{1,4}|\|)$\n?`)
)

// Elements without an end tag.
var void = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

func readable(s string, base *url.URL) (string, []string) {
	text, links := readPage(s, base, false)
	if len(text) < 300 { // perhaps the page keeps its text in an unusual place
		if t, l := readPage(s, base, true); len(t) > 2*len(text) {
			return t, l
		}
	}
	return text, links
}

// readPage does the work. With all it keeps menus and footers.
func readPage(s string, base *url.URL, all bool) (string, []string) {
	var out strings.Builder
	var links []string
	seen := map[string]int{}
	title, href := "", ""
	began := 0 // where the text of the link starts
	pre := false
	// While skip is set, everything is left out until its end tag at depth 0.
	skip, depth := "", 0
	write := func(t string) {
		if skip != "" {
			return
		}
		t = html.UnescapeString(t)
		if !pre {
			t = strings.Join(strings.FieldsFunc(" "+t+" ", func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " ")
			t = strings.TrimSuffix(strings.TrimPrefix(t, " "), " ")
		} else {
			t = strings.ReplaceAll(strings.ReplaceAll(t, "\x00", ""), " ", "\x00") // keeps the spaces of code
		}
		out.WriteString(t)
	}
	for len(s) > 0 {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			write(s)
			break
		}
		if i > 0 {
			write(s[:i])
			s = s[i:]
		}
		if strings.HasPrefix(s, "<!--") {
			if j := strings.Index(s[4:], "-->"); j >= 0 {
				s = s[4+j+3:]
				continue
			}
			break
		}
		if strings.HasPrefix(s, "<!") || strings.HasPrefix(s, "<?") {
			if j := strings.IndexByte(s, '>'); j >= 0 {
				s = s[j+1:]
				continue
			}
			break
		}
		t, n := nextTag(s)
		if n == 0 {
			write(s[:1])
			s = s[1:]
			continue
		}
		s = s[n:]
		if !t.end && rawText[t.name] {
			body := s
			if j := endOf(s, t.name); j >= 0 {
				body, s = s[:j], s[j:]
			} else {
				s = ""
			}
			if t.name == "title" && title == "" && skip == "" {
				title = strings.Join(strings.Fields(html.UnescapeString(body)), " ")
			}
			continue
		}
		if skip != "" {
			if t.name == skip && !t.alone {
				if t.end {
					depth--
				} else {
					depth++
				}
				if depth == 0 {
					skip = ""
				}
			}
			continue
		}
		if !t.end && !t.alone && !void[t.name] && (dropped[t.name] && !(all && menus[t.name]) || t.attr != "" && hidden.MatchString(t.attr) && t.name != "body" && t.name != "html") {
			skip, depth = t.name, 1
			continue
		}
		switch {
		case t.name == "a" && !t.end:
			href, began = "", out.Len()
			if m := hrefRe.FindStringSubmatch(t.attr); m != nil {
				if u, err := base.Parse(strings.TrimSpace(html.UnescapeString(m[1] + m[2] + m[3]))); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
					same := u.Host == base.Host && u.Path == base.Path && u.RawQuery == base.RawQuery
					if u.Fragment, u.RawFragment = "", ""; !same {
						href = u.String()
					}
				}
			}
		case t.name == "a":
			if href != "" && strings.TrimSpace(out.String()[began:]) != "" && seen[href] == 0 && len(links) < maxLinks {
				links = append(links, href)
				seen[href] = len(links)
				fmt.Fprintf(&out, " (link %d)", len(links))
			}
			href = ""
		case t.name == "td" || t.name == "th":
			if !t.end {
				out.WriteString(" | ")
			}
		case t.name == "pre":
			pre = !t.end
			out.WriteString("\n\n")
		case t.end && inner[t.name]:
		case block[t.name] != "":
			if t.end {
				out.WriteString(strings.TrimRight(block[t.name], "#- "))
			} else {
				out.WriteString(block[t.name])
			}
		}
	}
	text := spaces.ReplaceAllString(out.String(), " ")
	text = lineEnd.ReplaceAllString(text, "\n")
	text = loneDash.ReplaceAllString(text, "\n- ")
	text = empty.ReplaceAllString(text, "")
	text = strings.TrimSpace(gaps.ReplaceAllString(text, "\n\n"))
	if title != "" && text != "" && !strings.HasPrefix(text, "# "+title) {
		text = "Title: " + title + "\n\n" + text
	}
	return strings.ReplaceAll(text, "\x00", " "), links
}

// endOf finds the end tag of an element whose content isn't markup.
func endOf(s, name string) int {
	for at := 0; ; {
		i := strings.Index(s[at:], "</")
		if i < 0 {
			return -1
		}
		at += i
		if len(s) >= at+2+len(name) && strings.EqualFold(s[at+2:at+2+len(name)], name) {
			return at
		}
		at += 2
	}
}
