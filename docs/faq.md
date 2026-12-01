# FAQ

Short answers to common questions: root, privacy, the install script, updating, running services, changes that
are not listed, the install date, dates, other systems, uninstalling. To get started, see the [quick start](quick-start.md).

## Does it need root?

No. Run it as your normal user. A few files in `/etc` are readable only by root: hostprint lists them under "Not
readable as this user" instead of guessing what is inside. The output suggests checking them with sudo later: a
separate root check is planned. Don't run the whole scan with sudo today: your desktop settings and snapshots
belong to your user, and with sudo hostprint would look at root's instead.

## Does it send anything anywhere?

No. hostprint never uses the network. It reads files on your machine and writes its snapshots to your home folder,
nothing else.

It also asks snapd, the service that manages snaps, which channel each snap follows. That happens on a local
socket, on your machine, and only when snapd is already running. snapd itself goes online for its own updates, as it
always does; hostprint never makes it.

Only the install script uses the network, once: it downloads from hostprint.online (the script) and from GitHub (the
release). Like any download, both see your IP address.

## Is the install script safe?

It is short and you can [read it](https://github.com/polettoespana/hostprint/blob/main/scripts/install.sh) first. It
downloads the release for your processor, checks its SHA-256 against `checksums.txt`, and copies one file,
`hostprint`, to `~/.local/bin`. It uses no sudo and changes nothing else: no shell files, no system folders.

The checksum catches a broken or cut-off download. It cannot prove the release itself is genuine, because
`checksums.txt` comes from the same place. If you want to trust only the source code, build hostprint from source
(see the [quick start](quick-start.md#from-source)).

## How do I update?

Run the install command again: it replaces `hostprint` with the latest release. Your snapshots stay as they are.
See [Update](quick-start.md#update) in the quick start for the other ways to install.

## Is it a backup?

No. A snapshot keeps a hash and some metadata of each file, never what is inside, so you cannot restore a file from
it. hostprint tells you *what* you changed, so you know what to back up or redo. A script that redoes your changes on
a new machine (`hostprint export`) is planned, not available yet.

## What does it store about me?

A snapshot is a JSON file in your home folder, readable only by you. It holds:

- the name of the computer and when the scan ran;
- for each file: its path, a hash, its size, owner, permissions and dates, never the content;
- for packages: the name, version, and when and how they were installed or removed;
- for snaps: the name, version, revision, channel, confinement, and when it was first installed;
- for desktop settings: the keys written in your settings database, with their values. App state (window sizes,
  last folders) keeps only a hash.

Settings that hold where you are (world clocks, weather locations, night-light coordinates) are never stored, only
counted. Anything that looks like a secret gets no hash and no value: it is listed with ⚠ so you know it exists.

## Why isn't my change listed?

hostprint reads one source at a time, and today it covers files in `/etc`, apt packages, snaps, systemd services
and GNOME desktop settings. It does not see yet: Flatpak, files in your home folder, `/usr/local`, GNOME
extensions installed by hand, apt repositories and keys. They are coming, one at a time.

Within those sources, some things are counted rather than listed. Try `hostprint show --all`.

## Does it show which services are running?

No, on purpose. hostprint reads how your services are set up on disk: which ones you turned on, turned off or masked,
and the unit files you added. That is what a new machine needs to be like this one. Whether a service is running
right now, or failed a minute ago, changes all the time and is not a change you made, so it is not stored. To see it,
use `systemctl status` or `systemctl --failed`.

hostprint also never runs `systemctl` and never asks systemd anything: it only reads files.

## I changed a setting, but it isn't under "Changed by you"

Four common reasons:

- **You set it back to the default.** hostprint compares with the default, and it counts the setting under "set to
  the default".
- **It is app state, not a setting.** Window sizes, last folders and similar values that apps write by themselves are
  counted under "app state".
- **The app is gone.** Settings of apps you removed are counted under "left by removed apps".
- **An extension sets it.** Some settings are switched by an extension on its own, like the light/dark style by Night
  Theme Switcher. They are listed under "Changed by an extension or app", and their day/night switches are left out of
  `diff` (unless `--all`) and `since`.

`hostprint show dconf --all` lists them all.

## The install date is wrong or missing

hostprint finds the install moment in `/var/log/installer`. If that folder is missing (some cloud images, some
upgrades), or the date is wrong, tell it:

```sh
hostprint scan --install-date 2026-10-01T09:15
```

With only a date (`2026-10-01`), the whole day counts as "the install". Add the time to be precise.

You only need to give it once: later scans reuse the install date of your last scan, and the first line of the output
says where it came from. When the date changes, hostprint says so, and `hostprint diff` warns that files and packages
may look added, removed or reclassified because of the new date, not because of something you did.

## What do the dates mean?

- **Files:** when the file last changed.
- **Packages:** when apt installed or removed them (from apt's own history).
- **Desktop settings:** dconf keeps no dates. hostprint dates a setting between the two scans that saw it change, so
  `2026-10-20…10-21` means "changed after your scan of the 20th and before the one of the 21st". Scan now and then
  to keep these dates short.

## A package says "GNOME Software" or "marked manual"

That is how it was installed: from the Software app, from `apt install` on the command line, or by marking an
automatic package as manual (`apt-mark manual`). hostprint reads it from apt's history.

## Does it work on Debian, Fedora, Arch or macOS?

It is developed and tested on Ubuntu 26.04 with GNOME. Debian and other Debian-based systems keep the same package
records and will likely work, but this has not been checked yet. Fedora, openSUSE, Arch and macOS need their own
sources: they are on the roadmap.

## How do I remove hostprint and its data?

Delete the program, `~/.local/bin/hostprint` (or wherever you put it), and its data, the folder
`~/.local/share/hostprint/` (or `$XDG_DATA_HOME/hostprint/`). hostprint writes nothing else.

## Where do I report a problem?

Open an issue on [GitHub](https://github.com/polettoespana/hostprint/issues). Before pasting output, look at it:
it lists paths and package names from your machine.
