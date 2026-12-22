package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
)

const (
	skipEnv = "DISKWISE_NO_UPDATE" // set by the user: never look for updates
	doneEnv = "DISKWISE_UPDATED"   // set by Restart: do not look again at once
)

type (
	tickMsg   struct{}
	shareMsg  float64
	latestMsg struct {
		version string
		err     error
	}
	doneMsg struct{ err error }
)

type screen struct {
	u       *Updater
	ctx     context.Context
	cancel  context.CancelFunc
	send    func(tea.Msg)
	check   time.Duration
	frame   int
	version string // being installed
	share   float64
	done    bool
	skipped bool
	err     error
}

func tick() tea.Cmd {
	return tea.Tick(90*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (s *screen) Init() tea.Cmd {
	return tea.Batch(tick(), func() tea.Msg {
		ctx, cancel := context.WithTimeout(s.ctx, s.check)
		defer cancel()
		v, err := s.u.Latest(ctx)
		return latestMsg{v, err}
	})
}

func (s *screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		s.frame++
		return s, tick()
	case tea.KeyPressMsg:
		if k := msg.String(); k == "esc" || k == "ctrl+c" || k == "q" {
			s.skipped = true
			s.cancel()
			return s, tea.Quit
		}
	case latestMsg:
		s.version, s.err = msg.version, msg.err
		if s.version == "" || s.u.Managed() {
			return s, tea.Quit
		}
		return s, func() tea.Msg {
			return doneMsg{s.u.Install(s.ctx, s.version, func(f float64) { s.send(shareMsg(f)) })}
		}
	case shareMsg:
		s.share = float64(msg)
	case doneMsg:
		s.done, s.err = msg.err == nil, msg.err
		return s, tea.Quit
	}
	return s, nil
}

var (
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("#338ced"))
	good   = lipgloss.NewStyle().Foreground(lipgloss.Color("#0aac23"))
	dim    = lipgloss.NewStyle().Faint(true)
)

func (s *screen) View() tea.View {
	spin := accent.Render(string([]rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[s.frame%10]))
	switch {
	case s.done:
		return tea.NewView(good.Render("✓") + " Updated to diskwise " + s.version + "\n")
	case s.skipped || s.err != nil:
		return tea.NewView("")
	case s.version == "":
		return tea.NewView(spin + dim.Render(" Looking for updates"))
	case s.share >= 1:
		return tea.NewView(spin + " Installing diskwise " + s.version)
	}
	const width = 28
	n := int(s.share * width)
	return tea.NewView(fmt.Sprintf("%s Downloading diskwise %s  %s%s %3.0f%%  %s", spin, s.version, accent.Render(strings.Repeat("█", n)),
		dim.Render(strings.Repeat("░", width-n)), s.share*100, dim.Render("esc skips")))
}

// run shows the update. check limits the wait for the first answer.
func (u *Updater) run(check time.Duration) (*screen, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &screen{u: u, ctx: ctx, cancel: cancel, check: check}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		if s.version, s.err = u.Latest(ctx); s.version != "" && !u.Managed() {
			fmt.Println("Installing diskwise", s.version)
			s.err = u.Install(ctx, s.version, nil)
		}
		return s, nil
	}
	p := tea.NewProgram(s)
	s.send = p.Send
	_, err := p.Run()
	return s, err
}

// HowMise is the command that updates a copy installed by mise.
const HowMise = "mise upgrade github:cristiansteib/diskwise"

// AtStart updates a release before the app opens, and restarts it. Without
// a connection the app opens as it is.
func (u *Updater) AtStart() {
	if !u.Off() && os.Getenv(doneEnv) == "" {
		u.apply(checkTime)
	}
}

// Apply updates and restarts when the user asks for it in the app. It returns
// when that did not work.
func (u *Updater) Apply() { u.apply(askTime) }

func (u *Updater) apply(check time.Duration) {
	s, err := u.run(check)
	switch {
	case err != nil || s.skipped || s.version == "":
		return
	case u.Managed():
		fmt.Printf("diskwise %s is available. Update with: %s\n", s.version, HowMise)
		time.Sleep(checkTime)
	case s.err != nil:
		fmt.Fprintln(os.Stderr, "The update did not work:", s.err)
		time.Sleep(checkTime)
	default:
		err := u.Restart() // only returns when it failed
		fmt.Fprintln(os.Stderr, "Start diskwise again to use the new version:", err)
		os.Exit(1)
	}
}

// Now updates when the user asks for it.
func (u *Updater) Now() error {
	if !u.Released() {
		return errors.New("this is a local build; update it from its checkout")
	}
	s, err := u.run(askTime)
	switch {
	case err != nil:
		return err
	case s.err != nil:
		return s.err
	case s.skipped:
		return errors.New("cancelled")
	case s.version == "":
		fmt.Println("diskwise", u.Current, "is the latest version.")
	case u.Managed():
		fmt.Printf("diskwise %s is available. Update with: %s\n", s.version, HowMise)
	}
	return nil
}
