# Working on diskwise

Go, with Bubble Tea v2 for the interface. No cgo.

## Layout

- `internal/scan`: concurrent scan, size tree, disks, data format of the admin scanner
- `internal/rules`: `catalog.go` (what can be cleaned, with hints), `level.go`,
  `rules.go` (detection), `inuse*.go` (open files)
- `internal/clean`: delete, trash, path checks
- `internal/ui`, `internal/cli`: interface and commands
- `internal/update`: update from GitHub releases when the app starts
- `cmd/diskwise-scan`: the only program that runs as root

## Commands

```sh
mise install          # the tools
mise run test
mise run lint         # all systems
mise run install      # install this checkout
DISKWISE_SLOW=1 go test ./internal/cli          # also scans the whole disk
DUMP=$HOME go test ./internal/ui -run Dump -v   # print the screens
```

## Rules

- `cmd/diskwise-scan` stays read-only: no writes, no other programs, no settings.
- Every deletion goes through `clean.User.Check`.
- A new catalog entry needs all hint fields. The level follows from `Risk` and
  `Again`; choose the higher one when in doubt.
- Match by structure or marker files, not by a common folder name alone.
- Change `format` in `codec.go` when the data format or the categories change.
- Do not test on real data: use temporary folders.
- Docs state how things are now. No history, no personal data, no real paths.

## Release

Push a tag such as `v1.2.3`. CI runs on all systems, then GoReleaser publishes.
