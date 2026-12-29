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
| `drives.go`, `plist.go`, `descriptor.go` | Finds drives and tells them apart |
| `sys_*.go`, `desktop_*.go` | What differs between Linux, macOS and Windows |
| `app.go` | Permission, conversation, memory, tasks |
| `actions.go` | The agent's tools and what it is told about them |
| `context.go`, `steps.go` | How full the context is, compacting, and the steps of a task |
| `facts.go` | Names and values in `memory.txt` |
| `access.go` | Who may read whose memory |
| `sandbox.go`, `files.go` | Commands, and the files they work on |
| `web.go`, `readable.go` | Opening web pages, and turning them into text |
| `settings.go` | Settings that hold for all agents |
| `manage.go`, `commands.go` | Moving, copying, backups, and their commands |
| `engine.go`, `models.go` | llama.cpp, downloads, the Hugging Face and Ollama caches |
| `server.go`, `ui.html`, `desktop.go` | The window |
| `term.go`, `client.go`, `main.go` | The terminal |

## How an agent acts

The agent has six tools: `remember`, `forget`, `read_file`, `write_file`, `delete_message` and `send_message`. They use the model's native tool calling, so it needs a model that has it. grai asks llama-server whether the model's template does.

`remember` takes a name and a value and writes a Markdown list item, `- favourite colour: green (2026-12-26)`. Headings group facts, so `database:k` is the item `k` under the heading `database`. `read_file` takes such an address as well, also for an agent whose memory may be read: `alan/database:k`. Using a name again replaces the line where it stands. So memory works like a small key-value database, but it is a text file that any person, model or editor can read, and it fits on a 256 KB drive. Other text, and anything in a code block, is left alone. `facts.go` holds all of this.

An agent can change only its own `mem/` and remove messages from its own inbox. It can't touch `cfg/`. Two more tools need your permission: `run_command`, which works in a [sandbox](sandbox.md) without network, and `fetch_page`, for which grai [opens web pages](web.md). A message to another agent waits for your approval.

What it knows about all this comes from `geist.txt`, which `prefs.txt` names in a `prepend` line. It travels with the agent, so another app needs nothing more to explain the layout to a model. If the line or the file is missing, grai uses its built-in copy. If somebody has changed the file, grai shows it when it asks for permission.

## Access between agents

The rules are in `~/.local/state/grai/state.json`, and one function, `mayRead`, decides. It asks three things: does a rule cover it, is the reader allowed on this computer, and is the other agent allowed too. The model is told only about the agents it may read, but the check doesn't depend on the model behaving: a request without permission gets the same answer as a file that doesn't exist.

- `*` means every agent you have let in on this computer, now or later. `grai deny` makes exceptions.
- A move keeps an agent's access. A copy starts without any, because it is a new agent.
- If an agent's instructions were changed elsewhere, its access is dropped when you let it in again.
- When the drive of an agent that was read is unplugged, the engine is stopped as well, because it has seen that memory.

These rules hold inside grai. They don't stop a person with the drive, or another program that reads it.

## Decisions the proposal leaves open

These may be useful for a later draft of [GEIST.md](../GEIST.md).

- **What permission covers.** It belongs to the exact text of `system.txt`, `chat.txt` and every prepended file. The unchanged `geist.txt` doesn't count. grai knows the text of every release, so a better wording doesn't lead to a new question. If they change anywhere but in grai on this computer, grai asks again. Permission for tasks also covers the schedule and the task files.
- **Same name twice.** Two drives can both hold a Maxfield. They are separate agents. If one is sent a message, you choose which.
- **Who is who in `history.txt`.** A line whose name is the folder name is the agent. Everyone else is a person.
- **Temporary files.** The new version of a file is written as `.geist-new-NAME` beside the old one, then renamed. Names that start with a dot are ignored when reading.
- **File names.** Letters, digits, space, dot, hyphen and underscore, so that they work on FAT.
- **A full history.** The agent looks at the messages that are about to go. If no model can do that, they stay for a while, until the file is a quarter over its limit.
- **A long conversation.** What the model reads is limited by its context, and `history.txt` by its own size. When the messages no longer fit the context, the model summarises all but the newest, which keep half of the room. The summary is held in memory only: it belongs to the conversation, and in `mem/` other agents could read it. After a restart it is written again when it is needed. If you change a message from before the summary, the summary is dropped.
- **Long tool results.** Within one exchange, the oldest results of tools are shortened when they no longer fit. The last twelve steps are kept in memory, in short, for the messages that follow.
- **Files with a message.** A file is copied to `/work` as soon as it is added, and goes with the next message, which ends with a line such as `[Files: sales.csv (12 KB)]`, also in `history.txt`. `read_file` reads text files in `/work` in parts, without a permission for commands. A model without tools gets the first 4000 bytes of the newest three.
- **Announcing without doing.** Small models often end with "I will now read it" and call no tool. grai then reminds them, at most twice for each message.
- **Files in a memory.** `mem/` can hold any kind of file, also in subfolders. `save_file` copies one from `/work`, and the Memory window and `grai keep` add yours. A fifth of the drive (at most 1 GB) stays free, a file may have up to 100 MB, and an agent can replace or delete only files up to 16 MB, because the old version is held for an undo. Pictures can be kept, and commands can work on them, but grai doesn't show them to models yet.
- **A message for an agent that isn't here.** There is no outbox. The agent is told to keep the message as a task, and it sees in every conversation which agents are here.
- **A long memory.** From about 8 KB (less with a small context) grai asks the agent to rewrite it. The version before stays as `memory-before-tidy.txt`, because a small model can get this wrong.

## Safety, and its limits

- **Outside the agent's folder.** An agent's tools reach its own `mem/` and inbox, the `mem/` of agents it may read, and, once you approve, another agent's inbox. File names may contain folders inside `mem/`, up to four levels, but never lead out of it. All access goes through Go's `os.Root`, which keeps it on the drive, and links are refused at every step, which keeps it in the agent's folders.
- **Strangers' drives.** Only ordinary files up to 1 MB are read.
- **Pulling the drive out.** A file is written completely and synced, then renamed, then the folder is synced. FAT has no journal, so the rename itself is a very short moment of risk.
- **Unplugging.** The agent, its conversation and its undo steps are dropped, and llama-server is stopped if it had read them. If Ollama ran the model, grai tells it to unload it. Freed memory is returned to the system, though fragments can survive until it is reused. Text already printed in a terminal stays there.
- **Records on this computer.** `~/.local/state/grai/state.json` holds agents' names, fingerprints of what you allowed, access rules, chosen models, task times and a count of writes. It holds no instructions, memories or messages.
- **The window.** It is a page on 127.0.0.1, shown by an installed browser with a profile of its own and no access to any other address. Other programs and websites can't use it without a token that is only in a file you can read. If only Firefox is installed, it opens in an ordinary tab.
- **Passwords.** grai refuses to remember text that looks like a password or key. That is a net with holes: if you type one, it is in `history.txt`.
- **Poisoned messages.** A model can be fooled by text in its inbox. The damage is limited to its own memory, every change is shown, and each can be undone.
- **No encryption.** Use an encrypted drive or folder if you need it, and add it with `grai folder PATH`.

## Settings

The window changes these. They are kept in `~/.config/grai/config.json`, all optional. If you edit the file yourself, run `grai stop` afterwards.

| Name | Meaning |
| --- | --- |
| `name` | How you appear in the conversation. Default: your user name |
| `model` | Model for agents without a preference |
| `context` | Tokens read at once. Default: 16384 |
| `history_kb` | History limit written into a new agent's `history.txt`, 1 to 1024. Default: 32. Existing agents keep theirs, because the limit in the file is the same for every computer |
| `thinking` | Let models think before they answer |
| `work` | How agents that have commands or web pages should work, instead of grai's own text. Empty: say nothing |
| `quiet` | Don't open the window when a drive is plugged in |
| `engine_args` | More options for llama-server, for example `["-ngl", "20"]` |
| `server`, `server_key` | An OpenAI-compatible server to use as well |
| `folders` | Folders to treat like drives |
