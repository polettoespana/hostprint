# hostprint

**Everything you changed on your computer, without having to remember it.**

hostprint compares your machine with a fresh install of its system and lists what you changed: the packages you
installed and removed, the system configuration files you created or edited, the desktop settings you touched, and
when. It finds them on its own, from the records your system already keeps. You don't write a list of files to
track.

> **Status: in development, not released yet.** It works on Ubuntu (developed and tested on Ubuntu 26.04 with GNOME).
> Other Linux distributions and macOS will follow. There is no installable release yet: you build it from source.

## Why

Backup and dotfile tools (chezmoi, yadm, mackup…) save the files you tell them to save. The hard part is remembering
what you touched: a udev rule, a swap setting, a keyboard shortcut, a default app removed, a package installed to try
something. hostprint doesn't ask: it reads what the system already records.

## What it finds today (Ubuntu)

| Source | What you see | Compared with |
|---|---|---|
| Files in `/etc` | files you created or edited after the install | the package database (dpkg file lists and checksums, ucf), the install date |
| Packages (apt) | packages you installed, default packages you removed | apt's history and its "installed automatically" marks |
| Desktop settings (dconf / GNOME) | settings you changed | the GSettings defaults of your desktop (including Ubuntu's own) |

Not covered yet: snaps, Flatpak, systemd services you enabled, files in your home directory, `/usr/local`, GNOME
extensions installed by hand, apt repositories and keys. They are planned, one at a time.

## Privacy

- **No network, ever.** hostprint never sends anything anywhere.
- **No file contents.** Snapshots keep a hash and metadata of each file, never what is inside.
- **Secrets stay out.** Anything that looks like a secret (by name or by content: keys, tokens, passwords) gets no
  hash and no value; it is listed with ⚠ so you know it exists.
- **No location.** Desktop settings that hold where you are (world clocks, weather locations, night-light
  coordinates) are never stored, only counted.

## Try it

Requires Go 1.27.4 or later.

```sh
git clone https://github.com/polettoespana/hostprint.git
cd hostprint
go build -o hostprint ./cmd/hostprint
./hostprint scan
```

```
== Packages (apt) ==

Installed by you (17):
  2026-10-01   present    build-essential  (apt install)
  …
```

Then `hostprint diff` shows what changed since your last scan, and `hostprint since 7d` gives a timeline.

## Documentation

- [Quick start](docs/quick-start.md): build, the first scan and how to read it, snapshots, `diff`, `since`, all
  commands and options.
- [FAQ](docs/faq.md): root, privacy, missing changes, install date, dates, other systems, uninstalling.

Also on [hostprint.online/docs](https://hostprint.online/docs/).

## Roadmap

More sources one at a time (snaps and Flatpak, systemd services, home files, `/usr/local`, GNOME extensions, apt
repositories), output a non-expert can read, an installable release, `hostprint export` (a script that redoes your
changes on a new machine), then other Linux distributions and macOS.

## License

Apache License 2.0. Copyright Poletto 1976 S.L.U.

A [Poletto_](https://tech.poletto.es) project.
