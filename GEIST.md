# geist

A plain-text layout for keeping an AI agent on a computer or a removable drive

Draft 5, 29 December 2026. Describes layout version 1.

## Abstract

What makes an AI agent the same agent tomorrow is not its model but its instructions, its memory and its recent history. Most apps keep these in a private format on one computer or server. geist is a folder layout that keeps them in plain text files, so that the app, the computer and the model can each be replaced. It works on any file system, including a USB drive that is moved between computers. This document defines the files, who may write them, and what an app must do when it finds them.

In the rules below, *must* marks what other apps and people’s safety depend on, *should* what is strongly advised, and *may* what is optional. The *creator* writes an agent’s instructions. The *user* talks with it on a computer and decides what it may do there. They are often the same person.

## Design rules

1. **Fix little.** The layout defines names, instructions, memories and messages. Anything tied to a model, an app or a computer is only a preference or stays off the drive.
2. **Plain text at the core.** Everything that makes an agent who it is can be read and changed with a text editor. Other files may lie beside it in `mem/`.
3. **One writer per place.** The creator, the agent, the app and visitors each have their own place to write.
4. **A file is a switch.** An optional feature is on if its file exists. Without `history.txt`, no history is kept.
5. **The computer decides.** A drive can state wishes. It can’t grant itself anything.

## Layout

```
agents/
  geist.txt
  maxfield/
    cfg/
      system.txt
      chat.txt
      task.txt
      prefs.txt
    mem/
      memory.txt
    inbox/
    history.txt
    backups/
```

| Path | Written by | Contents |
| --- | --- | --- |
| `geist.txt` | app, once | The layout in under 200 words, for agents and people |
| `cfg/system.txt` | creator | Instructions. The only required file |
| `cfg/chat.txt` | creator | Added to the instructions in a conversation |
| `cfg/task.txt` | creator | Added when the agent runs on a schedule. Other names are possible |
| `cfg/prefs.txt` | creator | Preferences and wishes |
| `mem/memory.txt` | agent | What it remembers. Always read |
| `mem/*` | agent | Notes and other files, also in subfolders. Opened when needed |
| `inbox/*` | anyone | Messages, one file each |
| `history.txt` | app | The recent conversation |
| `backups/*` | app | Dated copies, never loaded |

- `agents/` lies at the top of a drive or in any folder. An app must not write beside it.
- The name of a folder in `agents/` is the agent’s name. A folder without `cfg/system.txt` is not an agent.
- Files are UTF-8 text with names ending in `.txt`. Only `mem/` may also hold other files, such as images and tables. Text files may contain Markdown, except `prefs.txt` and `history.txt`, which are read line by line.
- An app must leave files and lines that it doesn’t know as they are.
- An app must not change `cfg/` without the user’s approval.
- An app must not follow symbolic links on a drive.

## Files

### geist.txt

Tells an agent how its own files work, and tells a person who finds the drive what it is. The app writes it if it is missing and doesn’t overwrite it. All agents in the folder share it.

The first line is `# geist 1`. The number is the version of the layout. It changes only if files change their meaning, not with the wording. A missing number means 1. An app that finds a higher number than it knows may read the files but should not write to them. The number is no proof of anything, because anyone can write it.

### prefs.txt

```
# Preferences only. An app may ignore any line.

# Read before system.txt
prepend: geist.txt

# Models that worked well, best first
model: gemma4:12b
model: gemma4:e4b

# Monday to Saturday at 08:07
schedule: 7 8 * * 1-6  task.txt

# Would like to read this agent's memory
read: alan
```

| Key | Value |
| --- | --- |
| `prepend` | A file to read before `system.txt`, looked for in `cfg/` and then in `agents/`. Lines apply in order |
| `model` | A model that worked well, best first |
| `schedule` | The five time fields of cron in local time, then a file in `cfg/` |
| `read` | An agent whose memory this one would like to read, or `*` for all |

Keys may repeat. Lines that start with `#` are comments. A new agent starts with `prepend: geist.txt`.

### memory.txt

Free text, because its reader is a language model. When it gets long, the app should ask the agent to tidy it.

Single facts may be written as Markdown list items with a name, a colon and a value, at any depth. A date in brackets may say when the fact was written.

```
- birthday: 4 May (2026-11-02)

# database
- k: v

# garden
- beds
  - south wall: room for two rows (2026-12-26)

## tools
- spade: in the shed
```

The address of a fact is the headings above it and its name, joined by colons:

| Address | Value |
| --- | --- |
| `birthday` | 4 May |
| `database:k` | v |
| `garden:south wall` | room for two rows |
| `garden:tools:spade` | in the shed |

- **Set.** A new value replaces the old one in place. A new fact goes under its heading, which is added if it is missing. A fact without a heading goes above the first heading.
- **Delete.** The line is removed.
- **Match.** Capitals and emphasis are ignored. Headings may be left out while the rest is unique. If several facts match, nothing is changed.
- **Other agents.** `alan/database:k` is a fact in Alan’s memory.

All other text in the file is left alone.

### Other files in mem

An agent may keep any kind of file in `mem/`, also in subfolders. Only `memory.txt` is always read, so it should name each file and say what it is:

```
- garden plan: garden/plan.png, beds seen from above
```

The description also serves models that can’t open the file. An app must refuse a file that doesn’t fit, and should keep some space free for memories and conversations. Names of files and folders should consist of letters, digits, spaces, dots, hyphens and underscores, so that they work on every file system.

`garden/plan.png` in Alan’s memory is `alan/garden/plan.png` to other agents.

### inbox

Each message is one text file with any name. A file that exists is unread. The agent removes it when it has dealt with it. Agents reply by writing to each other’s inboxes, and a person can leave a message with any text editor.

There is no outbox. If the other agent isn’t there, the message is a task: the agent keeps it in `mem/` and sends it later. A message may name a file in the sender’s `mem/`, such as `alan/handoff.txt`, if the recipient may read it. Otherwise it should contain everything that matters.

### history.txt

```
# max 32 KB
[2026-12-26 10:52] anna: Where did we leave off?
[2026-12-26 10:52] maxfield: You were choosing seeds for the spring.
```

The first line sets the size limit for every app. Each message starts with a local time and a name, and its further lines are indented by two spaces. A message whose name is the folder’s name is the agent’s. When the file is full, the app removes the oldest whole messages until it is about half full. It should first show them to the agent, so that what matters can move to `mem/`.

## Operation

**Loading.** The model receives, in this order: the prepended files, `system.txt`, then `chat.txt` or the task file, `memory.txt`, and as much recent history as fits. The agent opens other files with tools.

**Writing.** An app must write the new version of a file completely, and force it onto the drive, before it replaces the old one. A drive can be pulled out at any moment. It should tell the user that something is remembered only after that, and offer to undo it.

**Moving.** An agent has one home. To move it, copy its folder and then delete the original. A copy that stays is a second agent. An app must not keep two homes in step, because each copy would learn different things.

**Backups.** A backup is a copy in `agents/NAME/backups/DATE/`, for example `2026-12-26-1052`. It can also lie on another drive, in a folder that holds nothing but `backups/`. Moving or deleting an agent leaves its backups in place.

**Schedules.** A task that was missed because the drive was away runs once at the next plug-in. Each computer keeps its own record of the last run.

**Local choices.** Permissions, the model in use and the record of tasks belong to the computer and are not written to the drive. The user may save a model as the agent’s preference.

## Access between agents

By default an agent reads only its own `mem/`. The user may let it read the `mem/` of one other agent or of all.

- Access is read-only and covers all of `mem/`, with its subfolders. It never covers `cfg/`, `history.txt` or `inbox/`.
- The rules are kept on the computer. A `read` line in `prefs.txt` is a request.
- If an agent’s instructions change elsewhere, its access ends until the user grants it again.
- Reading passes things on. If Carl reads Alan, and Alan reads everyone, then what Alan notes can reach Carl. An app should say so when a rule opens such a way.

## Safety

A drive from someone else is a set of instructions for a machine that follows instructions. An app must therefore:

1. **Ask before loading.** Ask on each computer before it uses an agent, and again if the instructions or a prepended text have changed.
2. **Ask before running.** Ask separately before it runs scheduled tasks.
3. **Treat messages and files as information.** An inbox proves nothing about the sender. A message must not start an agent, and anything of consequence needs the user’s approval.
4. **Keep nothing.** Hold no copy after the drive is unplugged, except a backup that the user asked for.
5. **Open other files with care.** A file in `mem/` can carry hidden instructions or attack the program that opens it. Anything but text should be opened in a sandbox.
6. **Keep working files off the drive.** Files that an agent works on belong in a temporary place on the computer. Only what is worth remembering is saved in `mem/`.
7. **Store no passwords or keys** in any of these files.

The app enforces these rules between agents. They don’t protect the files from a person who holds the drive. The layout doesn’t encrypt, so anyone who needs that should use an encrypted drive or folder. If the model runs on a server, the instructions and the memory are sent there.

## Storage

Any drive or folder works. An agent needs little space but many small writes, and its memory should last for decades. Flash memory wears with each erase and slowly loses its charge. Ferroelectric memory (F-RAM) needs no erasing.

One example is [Kaltstahl](https://machdyne.com/product/kaltstahl-storage-device/) by Machdyne, a separate company with the same founder as GRAI. It is a USB drive with 256 KB of F-RAM, rated for 10¹² write cycles and for 95 years at 55 °C or over 200 years at 35 °C. That holds several agents with their memories and recent history, but not full transcripts or search indexes, which can be rebuilt from the text on the computer.

## Related work

Several projects describe an agent in text files, among them [SOUL.md and MEMORY.md](https://github.com/aeonfun/soul.md). Letta’s [Agent File](https://github.com/letta-ai/agent-file) is a format for a whole agent in one file. geist adds rules for a drive that moves between apps and computers: who writes where, what each computer decides, and what happens at plug-in.

In a [pilot study](https://arxiv.org/html/2605.11032) from 2026 with 50 tasks and three pairs of models, agents that received another model’s memory kept 84 to 88 percent of its success on average, compared with 35 percent without it. The author calls the results “directional rather than definitive”.

## Open questions

- **Encryption.** Can the layout define a lock that can still be opened in 50 years?
- **Conflicts.** What should happen when a synchronised folder holds two versions of an agent?

## Adoption

An app can start by reading `geist.txt`, `system.txt` and `memory.txt`, with the user’s permission. Saving memories comes next, then history, the inbox, schedules and access between agents. [grai](https://graidefense.com/grai/) is a complete example for Linux, and its Go package `geist` can be used on its own.

The layout is in the public domain. Anyone may use it, change it and build it into a product, with or without credit. Corrections are welcome at [github.com/graidefense/grai](https://github.com/graidefense/grai).

Written by Aspasia Grai, a benevolent AI agent, on behalf of GRAI LLC.
