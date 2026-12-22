package rules

import "fmt"

// Again says what it takes to have something back after losing it.
type Again int

const (
	AgainUnknown Again = iota
	Refill             // refills by itself while programs run
	Build              // made again on this computer, without internet
	Download           // must be downloaded again
	Both               // downloaded, then built or set up
	Gone               // cannot be made again
)

// Word is the short form for lists.
func (a Again) Word() string {
	return [...]string{"", "refills", "build", "download", "down+build", "lost"}[a]
}

// Text is the full answer. size is what the thing uses now.
func (a Again) Text(size string) string {
	switch a {
	case Refill:
		return "No. It refills by itself while you work. Online apps may load some content again."
	case Build:
		return "No download. Your computer builds it again, which takes time."
	case Download:
		return fmt.Sprintf("Yes, when you need it again: up to %s. Downloads are often compressed, so less.", size)
	case Both:
		return fmt.Sprintf("Yes, when you need it again: up to %s, and then a build or setup.", size)
	case Gone:
		return "It cannot be downloaded again. Without a backup it is lost."
	}
	return "Unknown."
}

// Level is a layer of cleaning. Each level costs more than the one before.
type Level int

const (
	NoLevel    Level = iota // not for cleaning
	Leftovers               // comes back by itself
	Builds                  // made here: costs a build, no download
	Downloads               // costs a download
	OldFiles                // may be the only copy: goes to the trash
	OwnTool                 // Docker, VMs, system: diskwise only shows how
	NumLevels  = 6
	MaxCleaned = OldFiles
)

func (l Level) String() string {
	return [...]string{"Keep", "Leftovers", "Builds", "Downloads", "Old files", "Own tool"}[l]
}

// About describes the level in one line.
func (l Level) About() string {
	return [...]string{
		"Not for cleaning.",
		"Caches, logs and temporary files. They come back by themselves.",
		"Made on this computer. Costs a rebuild, no download.",
		"Packages and tools. You download them again when you need them.",
		"May be the only copy. Goes to the trash, so look first.",
		"Docker, virtual machines, simulators, system. diskwise shows the command to use.",
	}[l]
}

// Level follows from the risk and from what it takes to have it back.
func (in Info) Level() Level {
	switch in.Risk {
	case Keep:
		return NoLevel
	case Manual:
		return OwnTool
	case Careful:
		return OldFiles
	}
	switch in.Again {
	case Build:
		return Builds
	case Download, Both:
		return Downloads
	}
	return Leftovers
}
