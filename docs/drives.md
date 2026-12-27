# Drives

Any mounted USB drive or memory card works, and so does a folder (`grai folder PATH`). grai looks for `agents/` at the top of it.

## How grai recognises a drive

1. **Could it hold agents?** Every second or two, grai reads the system's list of mounted drives. It considers those on USB, memory cards and whatever the system calls removable. Internal disks are left out.
2. **Does it hold agents?** It looks for `agents/NAME/cfg/system.txt`. An external hard drive without that is left alone: nothing is written to it, and it doesn't appear in the window. You can still choose it as a place for an agent.
3. **Is it a Machdyne drive?** Machdyne drives report "Machdyne" as their maker. They are shown even when empty, get their F-RAM details, and are mounted if your desktop doesn't do it. Everything else works the same on any drive.

On macOS, grai looks at `/Volumes` and asks `diskutil` about each drive. On Windows, it goes through the drive letters. Mounting and formatting drives is left to the system there.

## Kaltstahl and FERRIT

They appear as ordinary USB drives. Most desktops mount them. Where nothing does, grai asks `udisksctl` to, which needs no root.

If grai shows "Not formatted yet", give the drive a file system. **This erases it.** Find its name with `lsblk -o NAME,SIZE,VENDOR,LABEL` (the vendor is Machdyne), then:

```
sudo mkfs.vfat -I -s 1 -r 112 -n KALT1 /dev/sdX
```

`-r 112` keeps the table of contents small, which leaves more of the 256 KB for the agent. Use another name for each drive: that is how you will tell them apart.

A fully used history takes 32 KB, and room for a second copy is needed while it is being replaced. Count on about 50 KB for an agent that has been used for a while.

## Several drives on a hub

- Drives with the same name are shown with their USB port, for example "KALTSTAHL (port 1-4.3)".
- Each agent needs your permission once. "Allow all" lets in a whole hub, after showing who is there.
- An agent never takes over a conversation unasked. If you unplug the one you are talking to, nobody replaces it until you choose.
- One model answers at a time. If two agents use different models, switching takes as long as loading does, so giving them the same model is faster.
- Tasks that fall due together run one after another.

Use a hub with its own power supply if drives drop out.

## The write-protect jumper

Kaltstahl has a solder jumper that makes the memory read-only. grai then talks to the agent as usual, says that nothing is being saved, and changes nothing. That suits an agent that should always start the same way.

## If a drive is lost

An agent that lives on a drive is only there. `grai backup NAME` puts a dated copy on this computer, or `grai backup NAME KALT2` on another drive. `grai restore NAME` brings it back.

## Removing a drive

Everything is on the drive when the answer is finished, so you can pull it out. If you prefer to eject it first, you can: grai doesn't hold the drive open.
