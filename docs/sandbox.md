# The sandbox

An agent that you allow gets the tool `run_command`. grai starts each command with [bubblewrap](https://github.com/containers/bubblewrap), a small program that Flatpak uses for the same purpose. grai doesn't contain it, so install it from your system.

## What a command sees

| Path | What it is |
| --- | --- |
| `/work` | The agent's temporary folder. Files you drop into the window and pages that the agent opens arrive here. The only place a command can write to and find again later |
| `/mem` | The agent's memory, read only. It changes through `remember`, `write_file` and `save_file`, where you see it and can undo it |
| `/others/NAME` | The memory of agents it may read, read only |
| `/usr`, `/bin`, `/lib` | Your installed programs, read only |
| `/tmp` | Empty for each command, at most 64 MB |

Everything else is missing: your home folder, `/etc`, the agent's instructions, other agents and other drives. There is no network at all, not even to this computer. The environment is empty.

A command may take 60 seconds, 20 seconds of processor time for each process and 2 GB of memory for each process. The model gets the first 8 KB of what it prints. Pressing Stop or unplugging the drive ends it.

## Why there is no network

A sandbox protects your computer from the agent. It doesn't protect the agent's memory, because the agent has to read that. With a network, a sentence hidden in some file could make a model send the memory away in one command. Web pages are opened by grai instead, where you can see the address: see [web.md](web.md).

The sandbox is made by the Linux kernel, so on macOS and Windows agents can't run commands yet.

## If it doesn't start

`grai settings`, Security, says what is wrong. Ubuntu 24.04 stops ordinary programs from making sandboxes until there is an AppArmor rule for them. Ubuntu keeps one for bubblewrap in a package:

```
sudo apt install bubblewrap apparmor-profiles
sudo install -m 644 /usr/share/apparmor/extra-profiles/bwrap-userns-restrict /etc/apparmor.d/
sudo apparmor_parser -r /etc/apparmor.d/bwrap-userns-restrict
```

The rule applies to every program that uses bubblewrap, so if a Flatpak misbehaves afterwards, remove the file again and restart.

## Limits

- A sandbox is as good as the Linux kernel underneath. Keep your system up to date.
- A command can fill the disk that holds `~/.cache`. One file can't take more than a quarter of the free space or 4 GB, but many files can.
- What a command prints reaches the model, and so can orders hidden in a file. They can't reach your computer or the network, but they can lead to a wrong answer or a wrong memory. grai shows every command and every change to the memory.
- The folder is deleted, not overwritten.
