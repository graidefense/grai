# grai

Plug in a drive and your AI agent is there. Unplug it and the agent leaves with you.

grai is a small chat program for Linux. It runs open models on your own computer, on the graphics card if there is one. What makes an agent *yours* (its instructions, its memory, your conversation) stays in plain text files on a drive you own. You can change the model, the computer or the app, and carry on with the same agent.

This repository holds two things:

- **[geist.md](geist.md)**, a proposal for the layout of those files. It is in the public domain, and any chat app may adopt it.
- **grai**, a program that uses it. One binary, no dependencies beyond Go's standard library, no vendored code.

## Try it

You need Linux and [Go](https://go.dev/dl/) 1.25 or later. You don't need a special drive: a USB stick or a folder works too.

```
git clone https://github.com/machdyne/grai
cd grai
make install        # puts grai in ~/.local/bin
grai setup          # engine, model, hotkey, start at login: one question each
grai new maxfield   # makes an agent on a plugged-in drive, or on this computer
grai
```

Then:

1. Tell Maxfield something. He remembers it, shows you one line about it, and `/undo` takes it back.
2. Type `/model` and pick another model in the middle of the conversation. He is still Maxfield.
3. Pull the drive out. He is gone from the list. Plug it into another computer and carry on.

**Super+G** opens and closes the window. It is optional, and it shows the same conversation as the terminal, live. `grai setup` sets the key on GNOME and prints the line to add for sway, i3, Hyprland, KDE and Xfce.

## Models

```
grai models                                  # what is installed, and what suits this computer
grai get gemma4:e4b                          # a short name from that list
grai get unsloth/Qwen4-35B-A3B-GGUF:Q4_K_M   # or any GGUF repository on Hugging Face
```

Models that Ollama has already downloaded show up by themselves. You can also drop any `.gguf` file into `~/.local/share/grai/models`.

The work is done by [llama.cpp](https://github.com/ggml-org/llama.cpp), which grai runs as a separate program. If you have `llama-server`, grai uses it. If not, `grai engine` fetches the project's own release and checks its checksum. The default build uses Vulkan, which works with AMD, Intel and NVIDIA cards. `grai engine cuda` and `grai engine rocm` get the makers' own versions. If the model is larger than the card, part of it runs on the processor. New models work as soon as llama.cpp supports them: run `grai engine` again to update.

To use another server that speaks the OpenAI protocol, set `"server"` in `~/.config/grai/config.json`. If it isn't on your computer, grai says so in the window, because the agent's instructions and memory are then sent there.

## One hub, eight agents

Every drive is its own card, and eight on one hub is a normal case. Each agent keeps its own memory, model and permission. A slow drive doesn't hold up the others. Agents can leave each other messages, and you approve each one. They take turns with the model, since most computers can only hold one at a time.

## Why F-RAM

An agent's memory is an unusual thing to store. It is tiny, it is rewritten after every exchange, and you may want it back in thirty years. grai writes the whole file again each time and doesn't say "Remembered" until it is on the drive.

Flash memory wears a little with every erase, and it slowly loses its charge. Ferroelectric memory (F-RAM) stores each bit as the position of atoms in a crystal. It needs no erasing, it writes at once, and it is rated for so many writes that wear stops being a question: a trillion cycles, once every second, is more than 31,000 years.

We make USB drives with it:

- **[Kaltstahl](https://machdyne.com/product/kaltstahl-storage-device/)**, 256 KB. Room for several agents with their memories and recent history. Rated to keep data for 95 years at 55 °C and over 200 years at 35 °C.
- **[FERRIT-8](https://machdyne.com/product/ferrit-8/)**, up to 64 MB in a lockable 1U rack case, with removable memory cards.

grai recognises both and mounts them if your desktop doesn't. Everything else works the same on any other drive. See [docs/drives.md](docs/drives.md).

## What grai promises

- Nothing is loaded from a drive until you allow it, and grai asks again if the agent's instructions change.
- Messages in an agent's inbox are treated as information, not as orders.
- Scheduled tasks need a separate yes on each computer.
- When a drive is unplugged, the agent is dropped and the engine that read it is stopped.
- There is no telemetry and no account. grai goes online only to download the engine or a model, or to use a server you set.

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

Version 0.1. Linux on x86-64 and arm64. If something in the layout is wrong or missing, please open an issue: that is what this version is for.

## Licence

The program is under the [Zero-Clause BSD licence](LICENSE): use it for anything, with or without credit. The geist layout is in the public domain. llama.cpp (MIT) and the models have their own licences and are not part of this repository.
