package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"diskwise/internal/rules"
	"diskwise/internal/scan"
)

// theme holds one set of colors for light and one for dark terminals.
type theme struct {
	text, dim, track, accent, selBG  color.Color
	good, warning, serious, critical color.Color
	cats                             [scan.NumCats]color.Color
}

func newTheme(dark bool) theme {
	c := lipgloss.Color
	t := theme{
		text: c("#191919"), dim: c("#666666"), track: c("#e7e7e7"), accent: c("#257de0"), selBG: c("#cce3fd"),
		good: c("#006c10"), warning: c("#8a5a00"), serious: c("#b34a12"), critical: c("#dc3c3d"),
	}
	cats := []string{"#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647", "#9c9c9c"}
	if dark {
		t = theme{
			text: c("#efefef"), dim: c("#9c9c9c"), track: c("#383838"), accent: c("#338ced"), selBG: c("#0f4a96"),
			good: c("#53c556"), warning: c("#fbb315"), serious: c("#f18a59"), critical: c("#eb6263"),
		}
		cats = []string{"#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef", "#eb6263", "#7a7a7a"}
	}
	for i := range t.cats {
		t.cats[i] = c(cats[i])
	}
	return t
}

func fg(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }
func bold(c color.Color, s string) string {
	return lipgloss.NewStyle().Foreground(c).Bold(true).Render(s)
}

// level returns the color of a level. Its number and name are always shown
// too, so the meaning does not depend on color.
func (t theme) level(l rules.Level) color.Color {
	return [...]color.Color{t.critical, t.good, t.accent, t.warning, t.serious, t.dim}[l]
}

// Human formats bytes the way Finder does.
func Human(n int64) string { return human(n) }

// Printable makes a file name safe to print.
func Printable(s string) string { return printable(s) }

// Ago says how long ago a time in unix seconds was.
func Ago(unix int64) string { return ago(unix) }

func human(n int64) string {
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if math.Abs(f) < 999.5 {
			if u == "B" || math.Abs(f) >= 99.95 {
				return fmt.Sprintf("%.0f %s", f, u)
			}
			return fmt.Sprintf("%.1f %s", f, u)
		}
		f /= 1000
	}
	return fmt.Sprintf("%.2f TB", f)
}

func count(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func ago(unix int64) string {
	if unix <= 0 {
		return "unknown"
	}
	d := int(time.Since(time.Unix(unix, 0)).Hours() / 24)
	switch {
	case d < 1:
		return "today"
	case d == 1:
		return "yesterday"
	case d < 60:
		return fmt.Sprintf("%d days ago", d)
	case d < 730:
		return fmt.Sprintf("%d months ago", d/30)
	}
	return fmt.Sprintf("%d years ago", d/365)
}

func pct(part, whole int64) string {
	if whole <= 0 {
		return "0%"
	}
	p := float64(part) * 100 / float64(whole)
	if p > 0 && p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

// clean makes a file name printable: names can hold escape sequences.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '�'
		}
		return r
	}, s)
}

// pad truncates or fills s to exactly w cells.
func pad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

func padLeft(s string, w int) string {
	return strings.Repeat(" ", max(0, w-ansi.StringWidth(s))) + s
}

// tail keeps the end of a path, which tells more than its beginning.
func tail(s string, w int) string {
	if n := ansi.StringWidth(s); n > w && w > 1 {
		return "…" + ansi.TruncateLeft(s, n-w+1, "")
	}
	return s
}

// block forces lines into exactly w by h cells.
func block(lines []string, w, h int) string {
	out := make([]string, max(h, 0))
	for i := range out {
		if i < len(lines) {
			out[i] = pad(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", max(w, 0))
		}
	}
	return strings.Join(out, "\n")
}

func wrap(s string, w int) []string {
	return strings.Split(ansi.Wrap(s, max(w, 8), "/"), "\n")
}

var eighths = []rune(" ▏▎▍▌▋▊▉")

// bar draws a horizontal bar with eighth-cell precision.
func bar(value, top int64, w int, c, track color.Color) string {
	if w <= 0 {
		return ""
	}
	n := 0
	if top > 0 && value > 0 {
		n = max(1, min(w*8, int(float64(value)/float64(top)*float64(w)*8+0.5)))
	}
	s := strings.Repeat("█", n/8)
	if n%8 > 0 {
		s += string(eighths[n%8])
	}
	rest := w - ansi.StringWidth(s)
	return fg(c, s) + fg(track, strings.Repeat("·", rest))
}

type segment struct {
	size  int64
	color color.Color
	char  string
}

// stacked draws parts of a whole in one line of exactly w cells.
func stacked(segs []segment, w int) string {
	ends := segmentEnds(segs, w)
	if ends == nil {
		return strings.Repeat(" ", max(w, 0))
	}
	var b strings.Builder
	at := 0
	for i, s := range segs {
		b.WriteString(fg(s.color, strings.Repeat(s.char, max(0, ends[i]-at))))
		at = max(at, ends[i])
	}
	return b.String()
}

// segmentEnds returns the cell after each part, or nil when all are empty.
func segmentEnds(segs []segment, w int) (ends []int) {
	var total, sum int64
	for _, s := range segs {
		total += s.size
	}
	if total <= 0 {
		return nil
	}
	for _, s := range segs {
		sum += s.size
		ends = append(ends, int(float64(sum)/float64(total)*float64(w)+0.5))
	}
	return ends
}
