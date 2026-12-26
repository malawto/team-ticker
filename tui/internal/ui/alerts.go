package ui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// AlertSettings is the saved choices about match alerts, and how to save
// changes to them.
type AlertSettings struct {
	On        bool
	SaveOn    func(on bool) error
	Delay     time.Duration // so alerts don't get ahead of a broadcast
	SaveDelay func(time.Duration) error
	Muted     []string // event ids of matches without alerts
	SaveMuted func(ids []string) error
}

// mutedKept is how many muted matches are remembered; older ones are over.
const mutedKept = 20

// alertDelays is what `d` steps through.
var alertDelays = []time.Duration{0, 15 * time.Second, 30 * time.Second, 45 * time.Second, time.Minute,
	90 * time.Second, 2 * time.Minute, 3 * time.Minute}

// alertsMsg is alerts for one match that are due to be shown.
type alertsMsg struct {
	matchID string
	alerts  []alert
}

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

// showAlerts shows alerts in the footer and as notifications, unless they or
// the match's have been turned off.
func (m *model) showAlerts(msg alertsMsg) tea.Cmd {
	if len(msg.alerts) == 0 || m.alertsOff || slices.Contains(m.muted, msg.matchID) {
		return nil
	}
	last := msg.alerts[len(msg.alerts)-1]
	m.notice = last.title + " · " + last.body
	return m.notifyCmd(msg.alerts)
}

// scheduleAlerts shows alerts once the chosen delay has passed. Whether
// they're turned off is checked then.
func (m *model) scheduleAlerts(msg alertsMsg) tea.Cmd {
	if len(msg.alerts) == 0 || m.alertDelay <= 0 {
		return m.showAlerts(msg)
	}
	return tea.Tick(m.alertDelay, func(time.Time) tea.Msg { return msg })
}

// lineupAlert announces the team's lineup for its next match, given the id
// of the match whose lineup was last seen. It returns the id to remember.
func lineupAlert(d *ticker.Document, seen string) (alertsMsg, string) {
	if len(d.Fixtures) == 0 {
		return alertsMsg{}, seen
	}
	next := d.Fixtures[0]
	lineups := d.MatchReports[next.EventID].Lineups
	if next.EventID == "" || next.EventID == seen || lineups == nil {
		return alertsMsg{}, seen
	}
	own := lineups.Home
	if next.HomeAway == "away" {
		own = lineups.Away
	}
	if len(own.Starters) == 0 {
		return alertsMsg{}, seen
	}
	names := make([]string, len(own.Starters))
	for i, p := range own.Starters {
		names[i] = p.Name
	}
	body := strings.Join(names, ", ")
	if own.Formation != "" {
		body = own.Formation + " · " + body
	}
	title := "Lineup: " + d.Team + " " + homeAwayLabel(next.HomeAway) + " " + next.Opponent
	return alertsMsg{next.EventID, []alert{{title, body}}}, next.EventID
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
		m.notice = "match alerts on (d sets a delay)"
		if m.alertDelay > 0 {
			m.notice = "match alerts on, " + delayText(m.alertDelay) + " late"
		}
		cmd = m.notifyCmd([]alert{{"Match alerts on", "Lineups, kick-off, goals, red cards and full time"}})
	}
	if m.saveAlerts != nil {
		if err := m.saveAlerts(!m.alertsOff); err != nil {
			m.notice += " (not saved: " + err.Error() + ")"
		}
	}
	return cmd
}

func delayText(d time.Duration) string { return fmt.Sprintf("%ds", int(d.Seconds())) }

// cycleDelay moves on to the next longer delay, or back to none, and saves it.
func (m *model) cycleDelay() {
	next := time.Duration(0)
	for _, d := range alertDelays {
		if d > m.alertDelay {
			next = d
			break
		}
	}
	m.alertDelay = next
	m.notice = "alerts as soon as they come in"
	if next > 0 {
		m.notice = "alerts held back " + delayText(next)
	}
	if m.alertsOff {
		m.notice += ", but they're off"
	}
	if m.saveDelay != nil {
		if err := m.saveDelay(next); err != nil {
			m.notice += " (not saved: " + err.Error() + ")"
		}
	}
}

// muteTarget is the match that `m` applies to: the open or selected one, or
// elsewhere the team's match that's on, else its next.
func (m model) muteTarget() (ticker.LeagueMatch, bool) {
	if m.doc == nil {
		return ticker.LeagueMatch{}, false
	}
	switch {
	case m.detail != nil:
		if m.detail.match == nil {
			return ticker.LeagueMatch{}, false
		}
		return *m.detail.match, true
	case m.tab == tabFixtures:
		if own := ownMatches(m.doc); m.fixtureIndex < len(own) {
			return asLeagueMatch(m.doc, own[m.fixtureIndex]), true
		}
	case m.tab == tabScores:
		if m.scoresIndex < len(m.doc.LeagueMatches) {
			return m.doc.LeagueMatches[m.scoresIndex], true
		}
	case m.doc.Mode == "live" && m.doc.Live != nil:
		l := m.doc.Live
		return asLeagueMatch(m.doc, ticker.Match{EventID: l.EventID, Opponent: l.Opponent, HomeAway: l.HomeAway}), true
	case len(m.doc.Fixtures) > 0:
		return asLeagueMatch(m.doc, m.doc.Fixtures[0]), true
	}
	return ticker.LeagueMatch{}, false
}

// canMute is whether there are alerts to come for a match.
func canMute(match ticker.LeagueMatch) bool {
	return match.IsTeam && match.State != "post" && match.EventID != ""
}

// muteHint is the footer's entry for `m`, or "" where it does nothing.
func (m model) muteHint() string {
	match, ok := m.muteTarget()
	switch {
	case !ok || !canMute(match):
		return ""
	case slices.Contains(m.muted, match.EventID):
		return "m unmute match · "
	}
	return "m mute match · "
}

// toggleMute turns alerts for one match off or back on and saves the choice.
func (m *model) toggleMute() {
	match, ok := m.muteTarget()
	switch {
	case !ok:
		m.notice = "no match to mute"
		return
	case !match.IsTeam:
		m.notice = "only " + m.doc.Team + " matches have alerts"
		return
	case match.State == "post":
		m.notice = "this match is over"
		return
	case match.EventID == "":
		m.notice = "can't mute this match yet"
		return
	}

	name := match.Home + " v " + match.Away
	// A new slice each time: models are copied, and would share this one.
	muted := slices.DeleteFunc(slices.Clone(m.muted), func(id string) bool { return id == match.EventID })
	if len(muted) < len(m.muted) {
		m.notice = "alerts on for " + name
		if m.alertsOff {
			m.notice = "unmuted " + name + ", but all alerts are off"
		}
	} else {
		muted = append(muted, match.EventID)
		muted = muted[max(0, len(muted)-mutedKept):]
		m.notice = "alerts off for " + name
	}
	m.muted = muted
	if m.saveMuted != nil {
		if err := m.saveMuted(muted); err != nil {
			m.notice += " (not saved: " + err.Error() + ")"
		}
	}
}
