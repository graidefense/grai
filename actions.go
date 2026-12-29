package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"graidefense.com/grai/geist"
)

// The tools an agent has. They reach only its own mem/ and inbox, the memory
// of agents it may read, and, with the user's approval, other inboxes.
var tools = json.RawMessage(`[
{"type":"function","function":{"name":"remember","description":"Keep one fact for later conversations. Each fact has a short name, and may be grouped under a heading, written heading:name. Using a name again replaces the old value.","parameters":{"type":"object","properties":{"name":{"type":"string","description":"for example: favourite colour, or garden:south wall"},"value":{"type":"string","description":"the fact itself, one line"}},"required":["name","value"]}}},
{"type":"function","function":{"name":"forget","description":"Remove a fact from your memory.","parameters":{"type":"object","properties":{"name":{"type":"string","description":"the name of the fact, or heading:name"}},"required":["name"]}}},
{"type":"function","function":{"name":"read_file","description":"Read one of your own files, a text file in /work, or a file of an agent whose memory you may read.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"garden.txt or garden/beds.csv, or /work/sales.csv, or alan/memory.txt for another agent's, or alan/garden:south wall for a single fact"},"part":{"type":"string","description":"which part of a long file in /work, for example 2"}},"required":["file"]}}},
{"type":"function","function":{"name":"write_file","description":"Save a longer note in a file of your own. It replaces the file, or adds to its end.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"a name such as garden.txt or garden/beds.csv"},"text":{"type":"string"},"add":{"type":"string","enum":["yes","no"],"description":"yes to add the text to the end of the file instead of replacing it"}},"required":["file","text"]}}},
{"type":"function","function":{"name":"delete_file","description":"Delete one of your own files that you no longer need.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"for example garden/beds.csv"}},"required":["file"]}}},
{"type":"function","function":{"name":"delete_message","description":"Delete a message from your inbox when you have dealt with it. It cannot be brought back.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"the message file"}},"required":["file"]}}},
{"type":"function","function":{"name":"send_message","description":"Leave a message for another agent. The person you talk with is asked first.","parameters":{"type":"object","properties":{"to":{"type":"string","description":"the agent's name"},"text":{"type":"string"}},"required":["to","text"]}}}
]`)

// runTool is offered as well to agents that may run commands.
var runTool = json.RawMessage(`{"type":"function","function":{"name":"run_command","description":"Run a shell command in your sandbox, without network, and see what it prints.","parameters":{"type":"object","properties":{"command":{"type":"string","description":"for example: awk -F, '{s+=$2} END {print s}' data.csv"}},"required":["command"]}}}`)

// saveTool too. It is how a picture or a table gets from /work into mem/.
var saveTool = json.RawMessage(`{"type":"function","function":{"name":"save_file","description":"Keep a file from /work for good, in your own memory. Only for what will still matter later. Space is small, so say with remember what the file holds.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"the file in /work, for example plan.png"},"to":{"type":"string","description":"the name to keep it under, for example garden/plan.png"}},"required":["file"]}}}`)

// webTool is offered to agents that may open web pages.
var webTool = json.RawMessage(`{"type":"function","function":{"name":"fetch_page","description":"Open a web page and read its text. Long pages come in parts.","parameters":{"type":"object","properties":{"url":{"type":"string","description":"the address, or the number of a link on the page you opened last"},"part":{"type":"string","description":"which part of a long page, for example 2"},"file":{"type":"string","description":"only to download the page: a file name such as page.html. It is saved in /work, where the person can get it too"}},"required":["url"]}}}`)

func toolList(run, web bool) json.RawMessage {
	all := string(bytes.TrimSuffix(bytes.TrimSpace(tools), []byte("]")))
	if run {
		all += "," + string(runTool) + "," + string(saveTool)
	}
	if web {
		all += "," + string(webTool)
	}
	return json.RawMessage(all + "]")
}

// Args holds the arguments of any tool.
type Args struct{ Name, Value, File, Text, To, Command, URL, Part, Add string }

// parseArgs accepts a number or yes/no where text was asked for, because
// models send "value": 42 when the value is 42.
func parseArgs(s string) (x Args, ok bool) {
	var m map[string]any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if d.Decode(&m) != nil {
		return x, false
	}
	for k, p := range map[string]*string{"name": &x.Name, "value": &x.Value, "file": &x.File, "text": &x.Text, "to": &x.To, "command": &x.Command, "url": &x.URL, "part": &x.Part, "add": &x.Add} {
		switch v := m[k].(type) {
		case nil:
		case string:
			*p = v
		case json.Number, bool:
			*p = fmt.Sprint(v)
		default:
			b, _ := json.Marshal(v)
			*p = string(b)
		}
	}
	return x, true
}

// cleanArgs writes the arguments back as plain text values, so that nothing
// odd a model made up, like a number of a thousand digits, upsets the server.
func cleanArgs(s string) string {
	x, _ := parseArgs(s)
	m := map[string]string{}
	for k, v := range map[string]string{"name": x.Name, "value": x.Value, "file": x.File, "text": x.Text, "to": x.To, "command": x.Command, "url": x.URL, "part": x.Part, "add": x.Add} {
		if v != "" {
			m[k] = v
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

var secret = regexp.MustCompile(`(?i)\b(password|passwort|passphrase|api[ -]?key|private key|secret key|pin code)\b\s*(is|ist|=|:)|\b(sk|ghp|gho|xox[a-z]|AKIA)[-_]?[A-Za-z0-9]{16,}|-----BEGIN [A-Z ]*PRIVATE`)

const noTools = `You can't save anything in this conversation, so don't say that you will remember something.`

// fingerprint covers every text that tells the agent who it is. Permission
// belongs to exactly these texts.
func fingerprint(ag *geist.Agent) string {
	parts := []string{ag.System(), ag.Chat()}
	for _, p := range ag.Prepended() {
		if !geist.IsHowTo(p.Text) { // grai's own text needs no permission
			parts = append(parts, p.File, p.Text)
		}
	}
	return hash(parts...)
}

// instructions is what the user is shown before allowing an agent. The
// standard geist.txt is left out, but not one that somebody has changed.
func instructions(ag *geist.Agent) string {
	s := strings.TrimSpace(ag.System() + "\n\n" + ag.Chat())
	for _, p := range ag.Prepended() {
		if !geist.IsHowTo(p.Text) {
			s += "\n\n" + p.File + ":\n" + p.Text
		}
	}
	return s
}
