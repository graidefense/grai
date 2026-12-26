package geist

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const defaultMax = 32 << 10

// Line is one message in history.txt.
type Line struct {
	Time time.Time
	Name string
	Text string
}

// History is the recent conversation. Max is the size limit in bytes.
type History struct {
	Max   int
	Lines []Line
}

var (
	maxRe  = regexp.MustCompile(`(?i)^#\s*max\s+(\d+)\s*(KB|MB|B)?`)
	lineRe = regexp.MustCompile(`^\[(\d{4}-\d\d-\d\d \d\d:\d\d)\] ([^:]+): ?(.*)$`)
)

func ParseHistory(s string) History {
	h := History{Max: defaultMax}
	for i, l := range strings.Split(s, "\n") {
		if m := maxRe.FindStringSubmatch(l); i == 0 && m != nil {
			n, _ := strconv.Atoi(m[1])
			switch strings.ToUpper(m[2]) {
			case "KB":
				n <<= 10
			case "MB":
				n <<= 20
			}
			if n >= 512 && n <= MaxFile {
				h.Max = n
			}
			continue
		}
		if m := lineRe.FindStringSubmatch(l); m != nil {
			t, err := time.ParseInLocation("2006-01-02 15:04", m[1], time.Local)
			if err == nil {
				h.Lines = append(h.Lines, Line{t, m[2], m[3]})
				continue
			}
		}
		if n := len(h.Lines); n > 0 {
			if strings.HasPrefix(l, "  ") {
				h.Lines[n-1].Text += "\n" + l[2:]
			} else if strings.TrimSpace(l) == "" {
				h.Lines[n-1].Text += "\n"
			}
		}
	}
	for i := range h.Lines {
		h.Lines[i].Text = strings.TrimRight(h.Lines[i].Text, "\n ")
	}
	return h
}

func (l Line) String() string {
	text := strings.ReplaceAll(strings.TrimSpace(l.Text), "\n", "\n  ")
	name := strings.TrimSpace(strings.NewReplacer(":", " ", "\n", " ").Replace(l.Name))
	return fmt.Sprintf("[%s] %s: %s\n", l.Time.Format("2006-01-02 15:04"), name, text)
}

func (h History) header() string {
	if h.Max%1024 == 0 {
		return fmt.Sprintf("# max %d KB\n", h.Max/1024)
	}
	return fmt.Sprintf("# max %d B\n", h.Max)
}

func (h History) String() string {
	var b strings.Builder
	b.WriteString(h.header())
	for _, l := range h.Lines {
		b.WriteString(l.String())
	}
	return b.String()
}

// Split is for a history that has grown past its limit. It returns the
// oldest whole messages, which are about to go, and what stays: about half.
func (h History) Split() (old []Line, rest History) {
	size := len(h.header())
	for _, l := range h.Lines {
		size += len(l.String())
	}
	if size <= h.Max {
		return nil, h
	}
	i := 0
	for ; i < len(h.Lines)-1 && size > h.Max/2; i++ {
		size -= len(h.Lines[i].String())
	}
	if size > h.Max { // a single message larger than the whole limit
		i = len(h.Lines)
	}
	return h.Lines[:i], History{h.Max, h.Lines[i:]}
}

// History returns the conversation, and false when no history is kept.
func (a *Agent) History() (History, bool) {
	s, err := a.d.Read(a.p("history.txt"))
	if err != nil {
		return History{Max: defaultMax}, false
	}
	return ParseHistory(s), true
}

func (a *Agent) SetHistory(h History) error {
	return a.d.Write(a.p("history.txt"), h.String())
}
