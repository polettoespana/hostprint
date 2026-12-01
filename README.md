# hostprint

**Everything you changed on your computer, without having to remember it.**

hostprint compares your machine with a fresh install of its system and lists what you changed: the packages and apps
you installed and removed, the system configuration files you created or edited, the desktop settings you touched,
and when. It finds them on its own, from the records your system already keeps. You don't write a list of files to
track.

> **Status: early release (v0.3).** It works on Ubuntu (developed and tested on Ubuntu 26.04 with GNOME), on 64-bit
> PCs (amd64) and ARM (arm64). Other Linux distributions and macOS will follow.

## Why

Backup and dotfile tools (chezmoi, yadm, mackup…) save the files you tell them to save. The hard part is remembering
what you touched: a udev rule, a swap setting, a keyboard shortcut, a default app removed, a package installed to try
something. hostprint doesn't ask: it reads what the system already records.

## What it finds today (Ubuntu)

| Source | What you see | Compared with |
|---|---|---|
| Files in `/etc` | files you created or edited after the install | the package database (dpkg file lists and checksums, ucf), the install date |
| Packages (apt) | packages you installed, default packages you removed | apt's history and its "installed automatically" marks |
| Apps (snap) | snaps you installed, with their channel; default snaps you removed | the snaps your system was installed with (the seed), and when each snap was first installed |
| Services (systemd) | services you turned on, turned off or masked; unit files and drop-ins you added | what the packages turned on (deb-systemd-helper's records), the presets, the install date |
| Desktop settings (dconf / GNOME) | settings you changed | the GSettings defaults of your desktop (including Ubuntu's own) |

Not covered yet: Flatpak, files in your home directory (other than settings and your systemd units), `/usr/local`, GNOME
extensions installed by hand, apt repositories and keys. They are planned, one at a time.

## Privacy

- **No network, ever.** hostprint never sends anything anywhere. (Only the installer below uses the network: it
  downloads from hostprint.online and GitHub, which see your IP address like any download.)
- **No file contents.** Snapshots keep a hash and metadata of each file, never what is inside.
- **Secrets stay out.** Anything that looks like a secret (by name or by content: keys, tokens, passwords) gets no
  hash and no value; it is listed with ⚠ so you know it exists.
- **No location.** Desktop settings that hold where you are (world clocks, weather locations, night-light
  coordinates) are never stored, only counted.

## Install

```sh
curl -fsSL https://hostprint.online/install.sh | sh
```

It downloads the build for your machine from the [latest release](https://github.com/polettoespana/hostprint/releases/latest),
checks its SHA-256 and puts `hostprint` in `~/.local/bin`. It needs no sudo and touches no other file.
[Read the script](scripts/install.sh) first if you like. Run the same command again to update.

Or download `hostprint_linux_amd64.tar.gz` (or `_arm64`) from the release page, or build from source (Go 1.27.4 or
later):

```sh
git clone https://github.com/polettoespana/hostprint.git && cd hostprint && go build -o hostprint ./cmd/hostprint
```

## Try it

```sh
hostprint scan
```

```
Files in /etc             3 changed by you · 2 changed with a tool
Packages (apt)            12 installed · 4 removed
Apps (snap)               3 installed · 1 removed
Services (systemd)        2 turned on · 1 turned off · 2 unit files
Desktop settings (dconf)  24 changed by you
```

`hostprint show` lists the details (or `hostprint show apt`, one source at a time). Then `hostprint diff` shows what
changed since your last scan, and `hostprint since 7d` gives a timeline.

## Documentation

- [Quick start](docs/quick-start.md): install, the first scan and its details (`show`), snapshots, `diff`, `since`, all
  commands and options.
- [FAQ](docs/faq.md): root, privacy, the install script, updating, missing changes, install date, dates, other
  systems, uninstalling.

Also on [hostprint.online/docs](https://hostprint.online/docs/).

## Roadmap

More sources one at a time (Flatpak, home files, `/usr/local`, GNOME extensions, apt
repositories), output a non-expert can read, a snap or apt package, `hostprint export` (a script that redoes your
changes on a new machine), then other Linux distributions and macOS.

## License

Apache License 2.0. Copyright Poletto 1976 S.L.U.

A [Poletto_](https://tech.poletto.es) project.
