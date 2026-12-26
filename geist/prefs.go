package geist

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Prefs is what cfg/prefs.txt asks for. The computer decides.
type Prefs struct {
	Models    []string
	Prepend   []string // files to read before system.txt
	Reads     []string // agents whose memory it would like to read, or "*" for all
	Schedules []Schedule
}

// Schedule is five cron fields and the name of a file in cfg/.
type Schedule struct {
	Spec string
	Task string
	f    [5]uint64
	any  [5]bool
}

func ParsePrefs(s string) Prefs {
	var p Prefs
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		v = strings.TrimSpace(v)
		if !ok || v == "" || strings.HasPrefix(k, "#") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "model":
			p.Models = append(p.Models, v)
		case "prepend":
			p.Prepend = append(p.Prepend, v)
		case "read":
			p.Reads = append(p.Reads, strings.ToLower(v))
		case "schedule":
			if c, err := ParseSchedule(v); err == nil {
				p.Schedules = append(p.Schedules, c)
			}
		}
	}
	return p
}

// PreferModel puts a model first and leaves every other line as it is.
func PreferModel(prefs, model string) string {
	line := "model: " + oneLine(model)
	var out []string
	done := false
	for _, l := range strings.Split(strings.TrimRight(prefs, "\n"), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "model") {
			if !done {
				out = append(out, line)
				done = true
			}
			if strings.TrimSpace(v) == oneLine(model) {
				continue
			}
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, line)
	}
	return strings.TrimLeft(strings.Join(out, "\n"), "\n") + "\n"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

var ranges = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}

func ParseSchedule(s string) (Schedule, error) {
	f := strings.Fields(s)
	if len(f) != 6 || !plainName(f[5]) {
		return Schedule{}, fmt.Errorf("a schedule is five time fields and a file name: %q", s)
	}
	c := Schedule{Spec: strings.Join(f[:5], " "), Task: f[5]}
	for i := range 5 {
		lo, hi := ranges[i][0], ranges[i][1]
		c.any[i] = strings.HasPrefix(f[i], "*")
		for _, part := range strings.Split(f[i], ",") {
			rng, stepS, hasStep := strings.Cut(part, "/")
			step, a, b := 1, lo, hi
			var err error
			if hasStep {
				if step, err = strconv.Atoi(stepS); err != nil || step < 1 {
					return c, fmt.Errorf("bad step in %q", part)
				}
			}
			if rng != "*" {
				from, to, isRange := strings.Cut(rng, "-")
				if a, err = strconv.Atoi(from); err != nil {
					return c, fmt.Errorf("bad field %q", part)
				}
				if isRange {
					if b, err = strconv.Atoi(to); err != nil {
						return c, fmt.Errorf("bad field %q", part)
					}
				} else if !hasStep {
					b = a
				}
			}
			if a < lo || b > hi || a > b {
				return c, fmt.Errorf("%q is out of range", part)
			}
			for v := a; v <= b; v += step {
				if i == 4 && v == 7 { // Sunday is 0 or 7
					c.f[i] |= 1
				} else {
					c.f[i] |= 1 << v
				}
			}
		}
	}
	return c, nil
}

func (c Schedule) day(t time.Time) bool {
	dom, dow := c.f[2]>>t.Day()&1 == 1, c.f[4]>>int(t.Weekday())&1 == 1
	if c.f[3]>>int(t.Month())&1 == 0 {
		return false
	}
	if c.any[2] || c.any[4] {
		return dom && dow
	}
	return dom || dow // the cron rule when both are given
}

// Last returns the latest time in (after, now] when the task was due. A task
// that was missed many times is still due only once.
func (c Schedule) Last(after, now time.Time) (time.Time, bool) {
	for d := 0; d < 366*5; d++ {
		day := time.Date(now.Year(), now.Month(), now.Day()-d, 0, 0, 0, 0, now.Location())
		if day.AddDate(0, 0, 1).Before(after) {
			break
		}
		if !c.day(day) {
			continue
		}
		for h := 23; h >= 0; h-- {
			if c.f[1]>>h&1 == 0 {
				continue
			}
			for m := 59; m >= 0; m-- {
				if c.f[0]>>m&1 == 0 {
					continue
				}
				t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, now.Location())
				if t.Hour() != h || t.After(now) { // skipped by a clock change, or not yet
					continue
				}
				if !t.After(after) {
					return time.Time{}, false
				}
				return t, true
			}
		}
	}
	return time.Time{}, false
}

var dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// String describes the common cases in words: "Monday to Saturday at 08:07".
func (c Schedule) String() string {
	f := strings.Fields(c.Spec)
	m, e1 := strconv.Atoi(f[0])
	h, e2 := strconv.Atoi(f[1])
	if e1 != nil || e2 != nil || f[2] != "*" || f[3] != "*" {
		return "on the schedule " + c.Spec
	}
	at := fmt.Sprintf("at %02d:%02d", h, m)
	if f[4] == "*" {
		return "every day " + at
	}
	from, to, isRange := strings.Cut(f[4], "-")
	a, e1 := strconv.Atoi(from)
	if e1 == nil && !isRange {
		return "every " + dayNames[a%7] + " " + at
	}
	if b, err := strconv.Atoi(to); e1 == nil && err == nil {
		return dayNames[a%7] + " to " + dayNames[b%7] + " " + at
	}
	return "on the schedule " + c.Spec
}
