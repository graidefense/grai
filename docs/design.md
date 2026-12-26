# How grai works

One background process looks for drives, runs the engine and serves the interfaces. The terminal and the window are both clients of it, so they show the same conversation.

```
terminal ─┐                         ┌─ drives (geist layout)
          ├─ grai, one per user ────┤
window ───┘   127.0.0.1 only        └─ llama-server (separate program)
```

| File | What it does |
| --- | --- |
| `geist/` | The layout: reading, safe writing, history, preferences, schedules |
| `drives.go` | Finds drives and tells them apart |
| `app.go` | Permission, conversation, memory, tasks |
| `actions.go` | What the agent is told, and how its requests are read |
| `engine.go`, `models.go` | llama.cpp, downloads, Ollama's models |
| `server.go`, `ui.html`, `desktop.go` | The window |
| `term.go`, `client.go`, `main.go` | The terminal |

## How an agent acts

The agent writes plain-text tags in its answer, such as `<remember>Anna is allergic to nuts.</remember>`. grai carries them out and hides them. Tool-calling formats differ from model to model; text works with all of them, which matters when the model can change in the middle of a conversation.

An agent can change only its own `mem/` and remove messages from its own inbox. It can't run programs, use the network or touch `cfg/`. A message to another agent waits for your approval.

## Decisions the proposal leaves open

These may be useful for the next draft of [geist.md](../geist.md).

- **What permission covers.** It belongs to the exact text of `system.txt` and `chat.txt`. If they change anywhere but in grai on this computer, grai asks again. Permission for tasks also covers the schedule and the task files.
- **Same name twice.** Two drives can both hold a Maxfield. They are separate agents. If one is sent a message, you choose which.
- **Who is who in `history.txt`.** A line whose name is the folder name is the agent. Everyone else is a person.
- **Temporary files.** The new version of a file is written as `.geist-new-NAME` beside the old one, then renamed. Names that start with a dot are ignored when reading.
- **File names.** Letters, digits, space, dot, hyphen and underscore, so that they work on FAT.
- **A full history.** The agent looks at the messages that are about to go. If no model can do that, they stay for a while, until the file is a quarter over its limit.
- **A long memory.** From about 8 KB (less with a small context) grai asks the agent to rewrite it. The version before stays as `memory-before-tidy.txt`, because a small model can get this wrong.

## Safety, and its limits

- **Strangers' drives.** All access goes through Go's `os.Root`, so a link on the drive can't reach other files on the computer. Only ordinary files up to 1 MB are read.
- **Pulling the drive out.** A file is written completely and synced, then renamed, then the folder is synced. FAT has no journal, so the rename itself is a very short moment of risk.
- **Unplugging.** The agent, its conversation and its undo steps are dropped, and llama-server is stopped if it had read them. Freed memory is returned to the system, though fragments can survive until it is reused. Text already printed in a terminal stays there.
- **Records on this computer.** `~/.local/state/grai/state.json` holds agents' names, fingerprints of what you allowed, chosen models, task times and a count of writes. It holds no instructions, memories or messages.
- **The window.** It is a page on 127.0.0.1, shown by an installed browser with a profile of its own and no access to any other address. Other programs and websites can't use it without a token that is only in a file you can read. If only Firefox is installed, it opens in an ordinary tab.
- **Passwords.** grai refuses to remember text that looks like a password or key. That is a net with holes: if you type one, it is in `history.txt`.
- **Poisoned messages.** A model can be fooled by text in its inbox. The damage is limited to its own memory, every change is shown, and each can be undone.
- **No encryption.** Use an encrypted drive or folder if you need it, and add it with `grai folder PATH`.

## Settings

`~/.config/grai/config.json`, all optional. Run `grai stop` after a change.

| Name | Meaning |
| --- | --- |
| `name` | How you appear in the conversation. Default: your user name |
| `model` | Model for agents without a preference |
| `context` | Tokens read at once. Default: 16384 |
| `thinking` | Let models think before they answer |
| `quiet` | Don't open the window when a drive is plugged in |
| `engine_args` | More options for llama-server, for example `["-ngl", "20"]` |
| `server`, `server_key` | An OpenAI-compatible server to use as well |
| `folders` | Folders to treat like drives |
