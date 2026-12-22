# diskwise

A terminal app for macOS, Linux and Windows that shows where disk space goes,
what you can clean, and what each thing costs to have again.

## Install

You need access to this repository and the [GitHub CLI](https://cli.github.com),
logged in with `gh auth login`.

macOS and Linux:

```sh
gh api repos/cristiansteib/diskwise/contents/install.sh -H "Accept: application/vnd.github.raw" | sh
```

Windows (PowerShell):

```powershell
gh api repos/cristiansteib/diskwise/contents/install.ps1 -H "Accept: application/vnd.github.raw" | Out-String | iex
```

Run the same command again to update.

## Use

```sh
diskwise                     # choose disks, then explore and clean
diskwise ~/code              # one folder
diskwise summary             # the clean-up list as text
diskwise clean --level 2     # what level 2 would clean; add --yes to do it
diskwise help                # all commands
```

In the app, `?` lists the keys. The commands print JSON with `--json`.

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

Nothing is removed before you confirm. System folders, SSH and GPG keys,
keychains and the main folders of your home are always refused.

## Admin rights

Without admin rights, some system folders cannot be measured.

- macOS and Linux: add ` -s -- --admin` to the end of the install command. It
  installs `diskwise-scan`, a root-owned program that only measures, and a sudo
  rule for that program alone. Any program that runs as you can then read the
  names and sizes of all files, but not their content.
- macOS also needs Full Disk Access for your terminal: System Settings >
  Privacy & Security.
- Windows: run `diskwise` in an administrator terminal.

Cleaning runs with your own rights on macOS and Linux.

## Limits

- Sizes are space on disk. APFS clones count in full, and so do hard links on
  Windows, so cleaning can free less than shown.
- Things under 10 MB are not listed.

To remove diskwise: `install.sh --uninstall`, or on Windows delete
`%LOCALAPPDATA%\Programs\diskwise`.
