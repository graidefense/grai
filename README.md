# grai

[![AI agents in plain text files that stay with you. grai is a small chat app for Linux.](docs/preview.png)](https://graidefense.com/grai/)

AI agents in plain text files that stay with you. Keep one on your computer, or move it to a drive and take it with you: plug it in and the agent is there, unplug it and the agent leaves with you.

grai is a small chat program for Linux, with early versions for macOS and Windows. It runs open models on your own computer, on the graphics card if there is one. What makes an agent *yours* (its instructions, its memory, your conversation) stays in plain text files on your computer or on a drive that you carry with you. You can change the model, the computer or the app, and carry on with the same agent.

This repository holds two things:

- **[GEIST.md](GEIST.md)**, a proposal for the layout of those files, also as a [PDF](https://github.com/graidefense/grai/releases/download/paper/geist.pdf). It is in the public domain, and any chat app may adopt it.
- **grai**, a program that uses it. One binary, no dependencies beyond Go's standard library, no vendored code.

## Try it

You don't need a drive to start. On Linux with an ordinary PC:

```
curl -L https://github.com/graidefense/grai/releases/latest/download/grai-linux-amd64.tar.gz | tar xz
./grai/grai install    # puts it in ~/.local/bin; you may need a new terminal
grai setup             # engine, model, hotkey, start at login: one question each
grai new maxfield      # makes an agent on this computer
grai
```

For other computers, change the name of the file:

| System | File |
| --- | --- |
| Linux, PC | `grai-linux-amd64.tar.gz` |
| Linux, ARM | `grai-linux-arm64.tar.gz` |
| Mac with Apple chip | `grai-macos-arm64.tar.gz` |
| Mac with Intel chip | `grai-macos-amd64.tar.gz` |
| Windows, PC | [`grai-windows-amd64.zip`](https://github.com/graidefense/grai/releases/latest/download/grai-windows-amd64.zip) |
| Windows, ARM | [`grai-windows-arm64.zip`](https://github.com/graidefense/grai/releases/latest/download/grai-windows-arm64.zip) |

Linux is the main system. **The programs for macOS and Windows are new and little tested.** They aren't signed, so Windows may warn you. On a Mac, download with `curl` as above, because macOS blocks unsigned programs that come from a browser. Agents can't run commands there yet, since the sandbox needs Linux. On Windows, unpack the zip, open a terminal in its folder and run `.\grai install`, then `grai setup` in a new terminal.

**To update**, download it again in the same way and run `./grai/grai install`. It takes the place of the old version and ends it, and the next `grai` starts the new one. Agents, settings and models stay as they are. Files you gave to agents are temporary and go when grai stops, so save what you need first. The engine updates separately: `grai engine`.

**To build it yourself** you need [Go](https://go.dev/dl/) 1.25 or later. On Ubuntu: `sudo snap install go --classic`.

```
git clone https://github.com/graidefense/grai
cd grai
make install        # puts grai in ~/.local/bin; later: git pull, make install, grai stop
```

Then:

1. Tell Maxfield something. He remembers it, shows you one line about it, and `/undo` takes it back.
2. Type `/model` and pick another model in the middle of the conversation. He is still Maxfield.
3. Plug in a drive and run `grai move maxfield KALT1`. Now he lives there. Pull the drive out and he is gone; plug it into another computer and carry on.

**Super+G** opens and closes the window. It is optional, and it shows the same conversation as the terminal, live. You can stop an answer, ask for another, change what you wrote, or write the next message while the agent is still answering. `grai setup` sets the key on GNOME and prints the line to add for sway, i3, Hyprland, KDE and Xfce.

## Managing agents

Every agent has one home, this computer or a drive. Managing them is copying folders, and these commands do it safely:

```
grai agents                           # who is where
grai edit maxfield                    # who he is and how he should behave
grai move maxfield KALT1              # take him with you
grai move maxfield computer           # bring him home
grai copy maxfield KALT2 otto         # a second, separate agent
grai backup maxfield                  # a dated copy that is never loaded
grai restore maxfield
```

## Who may read whose memory

An agent reads only its own memory until you say otherwise:

```
grai allow alan read '*'              # everyone; the quotes stop the shell from changing it
grai allow carl read alan
grai deny alan read greta             # an exception
grai access                           # the whole picture
```

Access means reading, never changing, and it covers memory, not instructions or conversations. grai also tells you about indirect ways: if Carl reads Alan and Alan reads everyone, what Alan writes down can reach Carl. The rules stay on this computer. grai shows a line in the conversation whenever one agent reads another.

## Files and commands

Drop files into the window, or give them in the terminal. They can be large, because the agent doesn't read them into its context. It looks into them with ordinary commands, such as `head`, `grep` and `awk`:

```
grai give alan sales.csv
grai allow alan run                   # the first time; the window asks too
```

The files are copied to a temporary folder on this computer, never to the drive. They go with your next message, and all of them are under **Files** beside the agent's name. What the agent makes is named below its answer, where you can save it. Text files can be read without commands. The folder is removed when the agent leaves, when you empty the conversation and when grai stops, so save what you want to keep.

What is worth remembering can go into the agent's memory instead: notes, tables, pictures or any other file, also in subfolders. Agents that may read that memory see these files too. The agent saves them itself, or you add one under **Memory** in the window or here:

```
grai keep alan plan.png               # into its memory, on its drive
```

Commands run in a sandbox made by [bubblewrap](https://github.com/containers/bubblewrap), which Flatpak uses too. Inside it there is no network, and nothing of your computer but its programs, these files and the memory the agent may read. Install it with `sudo apt install bubblewrap`, `sudo dnf install bubblewrap` or `sudo pacman -S bubblewrap`. See [docs/sandbox.md](docs/sandbox.md).

## Web pages

An agent can read web pages if you allow it. The window asks the first time you send it an address, or use the terminal:

```
grai allow alan web
```

grai opens the page and gives the agent its text. You see every address before it is opened and choose **Open it**, **Always open** that site, or **No**. Addresses that you wrote yourself are opened without a question. The agent can follow links and search Wikipedia, but it can't sign in, fill in forms or reach your own network. See [docs/web.md](docs/web.md).

## Longer work

For a task with several steps, an agent that may run commands or open web pages says what it plans, goes on step by step and checks the result. You see each step as it happens. Click one to see its command and what came of it. **Stop** ends it at any time, and after 40 steps it pauses until you write "go on".

A model can read only so much at once. This is its context. **Context**, beside the agent's name, shows how full it is and with what, and lets you change its length. When a conversation no longer fits, the agent summarises the older part and goes on with the summary. Your messages stay in `history.txt`. In the terminal: `/context`, `/context 32768` and `/compact`. The same window shows every word that the agent is told. How agents should work on a task is a text you can change in **grai settings**, General.

## Settings

**grai settings**, at the bottom of the list of agents, holds everything that isn't about one agent: your name, start at login, models and engine, what each agent may do, and backups. **Settings** beside an agent's name holds its model, instructions, home and backups. The commands on this page do the same things.

## Models

```
grai models                                     # what is here, and what suits this computer
grai get gemma4:e4b                             # a short name from that list
grai get hf:unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M   # from Hugging Face
grai get ollama:gemma4:12b                      # from Ollama's library
```

Nothing is stored twice. `hf:` models go into the shared Hugging Face cache, which llama.cpp and many other programs use too. `ollama:` models go into Ollama's own store. A few of those are packed so that only Ollama can read them. If it is running, grai lets it run them. Whatever is in either place already shows up by itself, and loose `.gguf` files can go into `~/.local/share/grai/models`.

Agents save memories by calling tools, so they need a model that can do that. All the suggested ones can. With another model you can still talk, and grai tells you that nothing new will be remembered.

The work is done by [llama.cpp](https://github.com/ggml-org/llama.cpp), which grai runs as a separate program. If you have `llama-server`, grai uses it. If not, `grai engine` fetches the project's own release and checks its checksum. The default build uses Vulkan, which works with AMD, Intel and NVIDIA cards. `grai engine cuda` and `grai engine rocm` get the makers' own versions. If the model is larger than the card, part of it runs on the processor. New models work as soon as llama.cpp supports them: run `grai engine` again to update.

To use another server that speaks the OpenAI protocol, set `"server"` in `~/.config/grai/config.json`. If it isn't on your computer, grai says so in the window, because the agent's instructions and memory are then sent there.

## One hub, eight agents

Every drive is its own card, and eight on one hub is a normal case. Each agent keeps its own memory, model and permission. A slow drive doesn't hold up the others. Agents can leave each other messages, and you approve each one. They take turns with the model, since most computers can only hold one at a time.

## Why F-RAM

An agent's memory is an unusual thing to store. It is tiny, it is rewritten after every exchange, and you may want it back in thirty years. grai writes the whole file again each time and doesn't say "Remembered" until it is on the drive.

Flash memory wears a little with every erase, and it slowly loses its charge. Ferroelectric memory (F-RAM) stores each bit as the position of atoms in a crystal. It needs no erasing, it writes at once, and it is rated for so many writes that wear stops being a question: a trillion cycles, once every second, is more than 31,000 years.

Machdyne makes USB drives with it:

- **[Kaltstahl](https://machdyne.com/product/kaltstahl-storage-device/)**, 256 KB. Room for several agents with their memories and recent history. Rated to keep data for 95 years at 55 °C and over 200 years at 35 °C.
- **[Edelstahl](https://machdyne.com/product/edelstahl/)**, 8 MB in a stainless steel case.
- **[FERRIT-8](https://machdyne.com/product/ferrit-8/)**, up to 64 MB in a lockable 1U rack case, with removable memory cards.
- **[FERRIT-16](https://machdyne.com/product/ferrit-16/)**, up to 128 MB in an aluminium cage, with removable memory cards.

grai recognises all of them and mounts them if your desktop doesn't. Everything else works the same on any other drive. See [docs/drives.md](docs/drives.md).

## What grai promises

- Nothing is loaded from a drive until you allow it, and grai asks again if the agent's instructions change.
- An agent reads another's memory only if you allowed it.
- Messages in an agent's inbox are treated as information, not as orders.
- An agent runs commands only if you allowed it, and only in a sandbox without network.
- An agent opens web pages only if you allowed it, and you see each new address first.
- Scheduled tasks need a separate yes on each computer.
- When a drive is unplugged, the agent is dropped and the engine that read it is stopped.
- There is no telemetry and no account. grai goes online only to download the engine or a model, to use a server you set, or to open a web page that you agreed to.

[docs/design.md](docs/design.md) explains how each of these works and where the limits are. The most important limit: the files are not encrypted, so whoever finds the drive can read it.

## Use the layout in your own program

The [`geist`](geist) package reads and writes the layout and does nothing else:

```go
d, _ := geist.Open("/media/anna/KALTSTAHL")
for _, a := range d.Agents() {
	fmt.Println(a.Title(), a.System(), a.Memory())
}
```

[example/](example) is a complete drive you can copy.

## Status

grai is young and changes often. The newest version is on the [releases page](https://github.com/graidefense/grai/releases/latest). If something in the program or the layout is wrong or missing, please [open an issue](https://github.com/graidefense/grai/issues).

## Licence

The program is under the [Zero-Clause BSD licence](LICENSE.md): use it for anything, with or without credit. The geist layout is in the public domain. llama.cpp (MIT) and the models have their own licences and are not part of this repository.
