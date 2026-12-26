package main

import (
	"regexp"
	"strings"
)

// Action is something the agent asked the app to do, written as a plain-text
// tag in its answer. Tags work with any model and any server; tool-calling
// formats differ from model to model.
type Action struct{ Verb, Arg, Text string }

var tags = map[string]string{"remember": "", "forget": "", "open": "", "done": "", "write": "file", "send": "to"}

var openTag = regexp.MustCompile(`^<(remember|forget|open|done|write|send)(?:\s+(file|to)\s*=\s*["']([^"'<>]*)["'])?\s*>`)

// split separates the words for the owner from the actions. While the answer
// is still arriving (final is false), a tag that isn't complete is held back.
// Text in code blocks is never an action.
func split(s string, final bool) (string, []Action) {
	var out strings.Builder
	var acts []Action
	code, lineStart := false, true
	for i := 0; i < len(s); {
		if lineStart {
			rest := strings.TrimLeft(s[i:], " ")
			if strings.HasPrefix(rest, "```") {
				code = !code
			} else if !final && rest != "" && len(rest) < 3 && strings.HasPrefix("```", rest) {
				break
			}
		}
		lineStart = s[i] == '\n'
		if s[i] != '<' || code {
			out.WriteByte(s[i])
			i++
			continue
		}
		m := openTag.FindStringSubmatch(s[i:])
		if m == nil || m[2] != tags[m[1]] {
			if !final && couldBeTag(s[i:]) {
				break
			}
			out.WriteByte('<')
			i++
			continue
		}
		body := s[i+len(m[0]):]
		end := strings.Index(body, "</"+m[1]+">")
		next := 0
		if end < 0 {
			if !final {
				break
			}
			// Small models sometimes forget to close a tag. For one-line
			// actions the end of the line is clear enough. A longer note
			// may have been cut off, so it isn't saved.
			if m[1] == "write" || m[1] == "send" {
				break
			}
			if end = strings.IndexByte(body, '\n'); end < 0 {
				end = len(body)
			}
			next = end
		} else {
			next = end + len(m[1]) + 3
		}
		text := strings.TrimSpace(body[:end])
		if m[1] != "write" && m[1] != "send" {
			text = strings.Join(strings.Fields(text), " ")
		}
		if text != "" {
			acts = append(acts, Action{m[1], strings.TrimSpace(m[3]), text})
		}
		i += len(m[0]) + next
		// Take the tag's own line away with it.
		if v := out.String(); (v == "" || strings.HasSuffix(v, "\n")) && i < len(s) && s[i] == '\n' {
			i++
			lineStart = true
		}
	}
	v := out.String()
	if final {
		return strings.TrimSpace(v), acts
	}
	return strings.TrimRight(strings.TrimLeft(v, " \n"), " \n"), acts
}

// couldBeTag says whether s might become a tag when more text arrives.
func couldBeTag(s string) bool {
	if len(s) > 200 || strings.ContainsAny(s, ">\n") {
		return false
	}
	for t := range tags {
		if strings.HasPrefix("<"+t, s) || strings.HasPrefix(s, "<"+t) && (len(s) == len(t)+1 || s[len(t)+1] == ' ') {
			return true
		}
	}
	return false
}

var secret = regexp.MustCompile(`(?i)\b(password|passwort|passphrase|api[ -]?key|private key|secret key|pin code)\b\s*(is|ist|=|:)|\b(sk|ghp|gho|xox[a-z]|AKIA)[-_]?[A-Za-z0-9]{16,}|-----BEGIN [A-Z ]*PRIVATE`)

const rules = `You are talking with OWNER. Your instructions, your memory and this conversation are plain text files in a place OWNER owns, so you stay yourself when the computer, the app or the model changes.

You can write the lines below. The app carries them out and hides them from OWNER, so say what you did in your own words when it matters.
<remember>one short fact</remember> keeps a fact for later conversations.
<forget>words from the memory</forget> removes the memory lines that contain those words.
<open>file name</open> shows you one of your other files.
<write file="name.txt">text</write> saves or replaces a longer note of your own.
<done>file name</done> removes a message from your inbox when you have dealt with it.
<send to="agent name">text</send> leaves a message for another agent, if OWNER agrees.

Remember what will still matter in a month: names, preferences, decisions, plans. Skip small talk and whatever you already remember. Never keep passwords or keys.
Example: OWNER says "I'm allergic to nuts." You write <remember>OWNER is allergic to nuts.</remember> and answer normally.`
