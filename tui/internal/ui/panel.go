package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// maxDelay is the longest delay that can be set.
const maxDelay = time.Hour

// The rows of the alerts and delay panel.
const (
	panelDelay = iota
	panelAlerts
	panelMatch
	panelRows
)

// panel is the open alerts and delay panel.
type panel struct {
	row   int
	input string // a delay being typed, applied on enter
}

// heldDoc is data waiting for the delay to pass.
type heldDoc struct {
	doc  *ticker.Document
	from time.Time // when the backend had it, which the delay counts from
}

// releaseMsg is a reminder to show held-back data that's due.
type releaseMsg struct{}

// hold queues new data and shows whatever is due. Everything goes through
// here, so neither an alert nor the screen gets ahead of the delay.
func (m *model) hold(doc *ticker.Document, now time.Time) tea.Cmd {
	from := now
	if t, ok := parseUTC(doc.GeneratedAt); ok && t.Before(now) {
		from = t
	}
	if n := len(m.held); n > 0 && doc.GeneratedAt != "" && m.held[n-1].doc.GeneratedAt == doc.GeneratedAt {
		return nil // fetched again before the backend had anything new
	}
	// Models are copied, and would share an appended-to slice.
	m.held = append(slices.Clone(m.held), heldDoc{doc, from})
	if m.doc == nil && doc.Mode != "live" {
		m.held = nil
		return m.show(doc) // starting up with no match on to give away
	}
	return m.release(now)
}

// release shows the held-back data that's due, in order, and arranges to be
// called again for the rest.
func (m *model) release(now time.Time) tea.Cmd {
	var cmds []tea.Cmd
	for len(m.held) > 0 {
		if wait := m.held[0].from.Add(m.delay).Sub(now); wait > 0 {
			cmds = append(cmds, tea.Tick(wait, func(time.Time) tea.Msg { return releaseMsg{} }))
			break
		}
		doc := m.held[0].doc
		m.held = m.held[1:]
		cmds = append(cmds, m.show(doc))
	}
	return tea.Batch(cmds...)
}

func delayText(d time.Duration) string {
	if d <= 0 {
		return "none"
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

// setDelay changes and saves the delay. A shorter one may make held-back data
// due at once.
func (m *model) setDelay(delay time.Duration) tea.Cmd {
	m.delay = max(0, min(delay, maxDelay))
	m.notice = "no delay"
	if m.delay > 0 {
		m.notice = "scores and alerts " + delayText(m.delay) + " behind"
	}
	if m.saveDelay != nil {
		if err := m.saveDelay(m.delay); err != nil {
			m.notice += " (not saved: " + err.Error() + ")"
		}
	}
	return m.release(time.Now())
}

// handlePanelKey is handleKey while the panel is open.
func (m model) handlePanelKey(key string) (tea.Model, tea.Cmd) {
	p := *m.panel
	m.panel = &p
	var cmd tea.Cmd
	switch key {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "esc":
		if p.input == "" {
			m.panel = nil
		}
		p.input = ""
	case "a", "d":
		m.panel = nil
	case "down", "j", "tab":
		p.row, p.input = (p.row+1)%panelRows, ""
	case "up", "k", "shift+tab":
		p.row, p.input = (p.row+panelRows-1)%panelRows, ""
	case "right", "l", "+", "=":
		p.row, p.input = panelDelay, ""
		cmd = m.setDelay(m.delay + time.Second)
	case "left", "h", "-":
		p.row, p.input = panelDelay, ""
		cmd = m.setDelay(m.delay - time.Second)
	case "backspace":
		p.input = p.input[:max(0, len(p.input)-1)]
	case "m":
		m.toggleMute(m.panelMatch())
	case "enter", " ":
		switch {
		case p.input != "":
			// Not applied while typing: on the way to 37, 3 would let
			// everything through.
			seconds, _ := strconv.Atoi(p.input)
			p.input = ""
			cmd = m.setDelay(time.Duration(seconds) * time.Second)
		case p.row == panelAlerts:
			cmd = m.toggleAlerts()
		case p.row == panelMatch:
			m.toggleMute(m.panelMatch())
		}
	default:
		// Digits typed quickly, or pasted, arrive together.
		if strings.Trim(key, "0123456789") == "" && len(p.input)+len(key) <= 4 {
			p.row = panelDelay
			p.input += key
		}
	}
	return m.clamped(), cmd
}

// panelMatch is the match the panel can mute: the open or selected one if it
// has alerts to come, else the team's current or next.
func (m model) panelMatch() (ticker.LeagueMatch, bool) {
	if match, ok := m.muteTarget(); ok && canMute(match) {
		return match, true
	}
	return m.teamMatch()
}

func (m model) panelLines() []string {
	p := *m.panel
	row := func(i int, label, value, help string) string {
		line := "  " + padRight(label, 14)
		if i == p.row {
			line = selectedStyle.Render("▸ " + padRight(label, 14))
		}
		return line + "  " + padRight(value, 9) + dimStyle.Render(help)
	}

	delay, delayHelp := delayText(m.delay), "←/→ by a second, or type the seconds"
	if p.input != "" {
		delay, delayHelp = p.input+"_", "enter to set, esc to cancel"
	}
	alerts, alertsHelp := winStyle.Render("on"), "enter to turn off"
	if m.alertsOff {
		alerts, alertsHelp = warnStyle.Render("off"), "enter to turn on"
	}
	match, matchHelp := dimStyle.Render("–"), "no match to come"
	if next, ok := m.panelMatch(); ok {
		match, matchHelp = winStyle.Render("on"), next.Home+" v "+next.Away+" · enter to mute"
		if slices.Contains(m.muted, next.EventID) {
			match, matchHelp = warnStyle.Render("muted"), next.Home+" v "+next.Away+" · enter to unmute"
		}
	}

	lines := []string{
		headingStyle.Render("Alerts and delay"), "",
		row(panelDelay, "Stream delay", delay, delayHelp),
		row(panelAlerts, "All alerts", alerts, alertsHelp),
		row(panelMatch, "This match", match, matchHelp),
		"",
	}
	for _, note := range []string{
		"The delay keeps scores, game logs and alerts at least that far behind, so they don't get ahead of your stream. " +
			"If alerts still beat it, add a few seconds; + and - do that from any tab.",
		"Alerts are for your team's lineup, kick-off, goals, red cards and full time.",
	} {
		for _, l := range wrap(note, min(m.width, 90)) {
			lines = append(lines, dimStyle.Render(l))
		}
	}
	return lines
}

// headerLine is the banner, with the alert and delay settings on the right
// where there's room for them.
func (m model) headerLine(banner string) string {
	delay := ""
	if m.delay > 0 {
		delay = " · " + delayText(m.delay) + " behind"
	}
	alerts := "alerts on"
	if match, ok := m.teamMatch(); ok && slices.Contains(m.muted, match.EventID) {
		alerts = "match muted"
	}
	if m.alertsOff {
		alerts = "alerts off"
	}
	for _, status := range []string{alerts + delay + " · a to change · ? help", alerts + delay + " · ? help", alerts + delay} {
		if gap := m.width - ansi.StringWidth(banner) - ansi.StringWidth(status); gap >= 2 {
			style := dimStyle
			if m.delay > 0 || alerts != "alerts on" {
				style = warnStyle
			}
			return banner + strings.Repeat(" ", gap) + style.Render(status)
		}
	}
	return banner
}
