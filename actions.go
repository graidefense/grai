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
// of agents it may read, and, with the owner's approval, other inboxes.
var tools = json.RawMessage(`[
{"type":"function","function":{"name":"remember","description":"Keep one fact for later conversations. Each fact has a short name, and may be grouped under a heading, written heading:name. Using a name again replaces the old value.","parameters":{"type":"object","properties":{"name":{"type":"string","description":"for example: favourite colour, or garden:south wall"},"value":{"type":"string","description":"the fact itself, one line"}},"required":["name","value"]}}},
{"type":"function","function":{"name":"forget","description":"Remove a fact from your memory.","parameters":{"type":"object","properties":{"name":{"type":"string","description":"the name of the fact, or heading:name"}},"required":["name"]}}},
{"type":"function","function":{"name":"read_file","description":"Read one of your own files, or a file of an agent whose memory you may read.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"garden.txt, or alan/memory.txt for another agent's, or alan/garden:south wall for a single fact"}},"required":["file"]}}},
{"type":"function","function":{"name":"write_file","description":"Save or replace a longer note in a file of your own.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"a simple name such as garden.txt"},"text":{"type":"string"}},"required":["file","text"]}}},
{"type":"function","function":{"name":"delete_message","description":"Delete a message from your inbox when you have dealt with it. It cannot be brought back.","parameters":{"type":"object","properties":{"file":{"type":"string","description":"the message file"}},"required":["file"]}}},
{"type":"function","function":{"name":"send_message","description":"Leave a message for another agent. The person you talk with is asked first.","parameters":{"type":"object","properties":{"to":{"type":"string","description":"the agent's name"},"text":{"type":"string"}},"required":["to","text"]}}}
]`)

// runTool is offered as well to agents that may run commands.
var runTool = json.RawMessage(`{"type":"function","function":{"name":"run_command","description":"Run a shell command in your sandbox, without network, and see what it prints.","parameters":{"type":"object","properties":{"command":{"type":"string","description":"for example: awk -F, '{s+=$2} END {print s}' data.csv"}},"required":["command"]}}}`)

func toolList(run bool) json.RawMessage {
	if !run {
		return tools
	}
	all := bytes.TrimSuffix(bytes.TrimSpace(tools), []byte("]"))
	return json.RawMessage(string(all) + "," + string(runTool) + "]")
}

// Args holds the arguments of any tool.
type Args struct{ Name, Value, File, Text, To, Command string }

// parseArgs accepts a number or yes/no where text was asked for, because
// models send "value": 42 when the value is 42.
func parseArgs(s string) (x Args, ok bool) {
	var m map[string]any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if d.Decode(&m) != nil {
		return x, false
	}
	for k, p := range map[string]*string{"name": &x.Name, "value": &x.Value, "file": &x.File, "text": &x.Text, "to": &x.To, "command": &x.Command} {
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
	for k, v := range map[string]string{"name": x.Name, "value": x.Value, "file": x.File, "text": x.Text, "to": x.To, "command": x.Command} {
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
		if p.Text != strings.TrimSpace(geist.HowTo) { // grai's own text needs no permission
			parts = append(parts, p.File, p.Text)
		}
	}
	return hash(parts...)
}

// instructions is what the owner is shown before allowing an agent. The
// standard geist.txt is left out, but not one that somebody has changed.
func instructions(ag *geist.Agent) string {
	s := strings.TrimSpace(ag.System() + "\n\n" + ag.Chat())
	for _, p := range ag.Prepended() {
		if p.Text != strings.TrimSpace(geist.HowTo) {
			s += "\n\n" + p.File + ":\n" + p.Text
		}
	}
	return s
}
