# diskwise

A terminal app for macOS, Linux and Windows that shows where disk space goes,
what you can clean, and what each thing costs to have again.

## Install

With [mise](https://mise.jdx.dev), on any system:

```sh
mise use -g github:cristiansteib/diskwise
```

Without mise, on macOS and Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/cristiansteib/diskwise/main/install.sh | sh
```

Without mise, on Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/cristiansteib/diskwise/main/install.ps1 | iex
```

The app updates itself when it starts. While it runs, it shows its version at the
bottom, and `u` installs a newer one and opens it on the same screen. Set `DISKWISE_NO_UPDATE=1` to turn this off.
A copy installed by mise is updated by mise.

## Use

```sh
diskwise                     # choose disks, then explore and clean
diskwise ~/code              # one folder
diskwise summary             # the clean-up list as text
diskwise clean --level 2     # what level 2 would clean; add --yes to do it
diskwise help                # all commands
```

Everything in the app works with the mouse and the keyboard. In Overview, open a
kind of file to see what it holds and clean it there, or a level to see what it
cleans. A chart shows what you marked by kind, and shrinks while it is cleaned.

`?` lists the keys. The commands print JSON with `--json`.

## Levels

Each level includes the ones before it.

| Level | What it holds | To have it again |
|---|---|---|
| 1 Leftovers | caches, logs, temporary files | comes back by itself |
| 2 Builds | build output, compiler caches | a rebuild, no download |
| 3 Downloads | packages, dependencies, unused tool versions | a download |
| 4 Old files | old installers, sessions, unused versions | may be the only copy; goes to the trash |
| 5 Own tool | Docker, virtual machines, simulators, system | diskwise only shows the command |

A level never picks these; mark them yourself:

- files that a running program has open (macOS and Linux; Windows refuses to
  delete them)
- builds, dependencies and files changed in the last 2 days
- the trash itself

Build folders with a finished release (`.dmg`, `.apk`, …) and caches with a Git
repository inside count as level 4.

Nothing is removed before you confirm. System folders, SSH and GPG keys,
keychains and the main folders of your home are always refused.

## Admin rights

Without admin rights, some system folders cannot be measured.

- macOS and Linux: add ` -s -- --admin` to the end of the install command. It
  installs `diskwise-scan`, a root-owned program that only measures, and a sudo
  rule for that program alone. Any program that runs as you can then read the
  names and sizes of all files, but not their content.
- The scanner is not updated with the app. Run the same command to update it.
- macOS also needs Full Disk Access for your terminal: System Settings >
  Privacy & Security.
- Windows: run `diskwise` in an administrator terminal.

Cleaning runs with your own rights on macOS and Linux.

## Limits

- Sizes are space on disk. Cleaning frees less than shown when files share their
  data with others that stay: APFS clones and hard links (pnpm, Conda).
- Things under 10 MB are not listed.

To remove diskwise: add ` -s -- --uninstall` to the install command, or on Windows delete
`%LOCALAPPDATA%\Programs\diskwise`.
