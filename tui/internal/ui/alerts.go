package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// alert is a notification about the team's own match.
type alert struct{ title, body string }

// ownMatch is where the team's current match stands in one document.
type ownMatch struct {
	id       string
	state    string // "in", "post", or "" when there's none on
	opponent string
	away     bool
	us, them int
	events   []ticker.MatchEvent
}

func ownMatchIn(d *ticker.Document) ownMatch {
	number := func(n *int) int {
		if n == nil {
			return 0
		}
		return *n
	}
	switch {
	case d.Mode == "live" && d.Live != nil:
		l := d.Live
		return ownMatch{l.EventID, "in", l.Opponent, l.HomeAway == "away", number(l.Score.Team), number(l.Score.Opponent), l.Events}
	case d.Mode == "matchday" && d.Matchday != nil && d.Matchday.FinalScore != nil:
		m := d.Matchday
		return ownMatch{m.EventID, "post", m.Opponent, m.HomeAway == "away", number(m.FinalScore.Team), number(m.FinalScore.Opponent), m.Events}
	}
	return ownMatch{}
}

// scoreline is e.g. "Hull City 0-1 Liverpool", home side first.
func (o ownMatch) scoreline(team string) string {
	if o.away {
		return fmt.Sprintf("%s %d-%d %s", o.opponent, o.them, o.us, team)
	}
	return fmt.Sprintf("%s %d-%d %s", team, o.us, o.them, o.opponent)
}

// count is how many goals (or red cards) the events list for a side, and the
// latest of them.
func (o ownMatch) count(side string, redCards bool) (n int, last ticker.MatchEvent) {
	for _, e := range o.events {
		if e.Side == side && (e.Kind == "red_card") == redCards {
			n++
			last = e
		}
	}
	return n, last
}

// matchAlerts is what happened in the team's match since it was last seen
// (the zero ownMatch if it hasn't been): kick-off, goals, goals ruled out,
// red cards and full time.
func matchAlerts(old, now ownMatch, team string) []alert {
	same := old.state != "" && old.id == now.id && old.opponent == now.opponent
	if now.state == "" || same && old.state == "post" {
		return nil
	}
	score := now.scoreline(team)

	var alerts []alert
	if !same {
		// Missed the start of it, so there's nothing to compare with.
		switch {
		case now.state == "post":
			return []alert{{"Full time", score}}
		case now.us+now.them > 0:
			return []alert{{"Match under way", score}}
		}
		return []alert{{"Kick-off", score}}
	}

	goals := func(club, side string, was, is int) {
		if is < was {
			alerts = append(alerts, alert{"Goal ruled out: " + club, score})
			return
		}
		if is == was {
			return
		}
		body := score
		// The events can lag behind the score; name the scorer only if the
		// goal is listed.
		if n, e := now.count(side, false); n == is && e.Player != "" {
			body += " · " + e.Player
			switch e.Kind {
			case "own_goal":
				body += " (OG)"
			case "penalty":
				body += " (pen)"
			}
			body += " " + e.Clock
		}
		title := "Goal: " + club
		if side == "team" {
			title = "GOAL! " + club
		}
		alerts = append(alerts, alert{title, body})
	}
	goals(team, "team", old.us, now.us)
	goals(now.opponent, "opponent", old.them, now.them)

	for _, side := range []struct{ name, club string }{{"team", team}, {"opponent", now.opponent}} {
		was, _ := old.count(side.name, true)
		if n, e := now.count(side.name, true); n > was {
			alerts = append(alerts, alert{"Red card: " + side.club, e.Player + " " + e.Clock + " · " + score})
		}
	}
	if now.state == "post" {
		alerts = append(alerts, alert{"Full time", score})
	}
	return alerts
}

// notifyDesktop rings the terminal bell and shows a desktop notification.
// Either may be unavailable (over SSH, say), which isn't worth reporting.
func notifyDesktop(a alert) {
	fmt.Fprint(os.Stdout, "\a")
	if runtime.GOOS == "darwin" {
		// Passed as arguments, so the text is never run as script.
		_ = exec.Command("osascript", "-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run", "--", a.title, a.body).Run()
		return
	}
	_ = exec.Command("notify-send", "--app-name=team-ticker-view", "--", a.title, a.body).Run()
}

func (m model) notifyCmd(alerts []alert) tea.Cmd {
	if len(alerts) == 0 || m.notify == nil {
		return nil
	}
	notify := m.notify
	return func() tea.Msg {
		for _, a := range alerts {
			notify(a)
		}
		return nil
	}
}

// toggleAlerts turns alerts on or off and saves the choice. Turning them on
// sends one, to show that they get through.
func (m *model) toggleAlerts() tea.Cmd {
	m.alertsOff = !m.alertsOff
	var cmd tea.Cmd
	if m.alertsOff {
		m.notice = "match alerts off"
	} else {
		m.notice = "match alerts on"
		cmd = m.notifyCmd([]alert{{"Match alerts on", "Kick-off, goals, red cards and full time"}})
	}
	if m.saveAlerts != nil {
		if err := m.saveAlerts(!m.alertsOff); err != nil {
			m.notice += " (not saved: " + err.Error() + ")"
		}
	}
	return cmd
}
