package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// liveDoc has Liverpool away at Hull City in progress, with a report.
func liveDoc(us, them int, events ...ticker.MatchEvent) *ticker.Document {
	doc := testDoc()
	doc.Mode, doc.Idle = "live", nil
	doc.Live = &ticker.Live{EventID: "50", Opponent: "Hull City", HomeAway: "away",
		Score: ticker.Score{Team: &us, Opponent: &them}, StatusDetail: "67'", Events: events}
	doc.MatchReports = map[string]ticker.MatchReport{"50": {StatusDetail: "66'", HomeAbbreviation: "HUL", AwayAbbreviation: "LIV",
		Events: []ticker.ReportEvent{
			{Kind: "yellow_card", Clock: "5'", Side: "home", Player: "Early Booking"},
			{Kind: "goal", Clock: "23'", Side: "away", Player: "Florian Wirtz", AwayScore: 1},
		}}}
	return doc
}

func finalDoc(us, them int, events ...ticker.MatchEvent) *ticker.Document {
	doc := liveDoc(us, them)
	doc.Mode, doc.Live = "matchday", nil
	doc.Matchday = &ticker.Matchday{EventID: "50", Opponent: "Hull City", HomeAway: "away",
		FinalScore: &ticker.Score{Team: &us, Opponent: &them}, Events: events}
	return doc
}

func TestMatchAlerts(t *testing.T) {
	wirtz := ticker.MatchEvent{Kind: "goal", Clock: "23'", Player: "Florian Wirtz", Side: "team"}
	pen := ticker.MatchEvent{Kind: "penalty", Clock: "50'", Player: "Hull Striker", Side: "opponent"}
	red := ticker.MatchEvent{Kind: "red_card", Clock: "60'", Player: "Hull Defender", Side: "opponent"}
	cases := []struct {
		name string
		docs []*ticker.Document
		want []string // for the last document
	}{
		{"starting up mid-match", []*ticker.Document{liveDoc(1, 0, wirtz)}, nil},
		{"kick-off", []*ticker.Document{testDoc(), liveDoc(0, 0)}, []string{"Kick-off|Hull City 0-0 Liverpool"}},
		{"joined late", []*ticker.Document{testDoc(), liveDoc(1, 0, wirtz)}, []string{"Match under way|Hull City 0-1 Liverpool"}},
		{"nothing new", []*ticker.Document{liveDoc(1, 0, wirtz), liveDoc(1, 0, wirtz)}, nil},
		{"goal", []*ticker.Document{liveDoc(0, 0), liveDoc(1, 0, wirtz)}, []string{"GOAL! Liverpool|Hull City 0-1 Liverpool · Florian Wirtz 23'"}},
		{"goal before its event", []*ticker.Document{liveDoc(1, 0, wirtz), liveDoc(2, 0, wirtz)}, []string{"GOAL! Liverpool|Hull City 0-2 Liverpool"}},
		{"their penalty", []*ticker.Document{liveDoc(1, 0, wirtz), liveDoc(1, 1, wirtz, pen)}, []string{"Goal: Hull City|Hull City 1-1 Liverpool · Hull Striker (pen) 50'"}},
		{"ruled out", []*ticker.Document{liveDoc(1, 0, wirtz), liveDoc(0, 0)}, []string{"Goal ruled out: Liverpool|Hull City 0-0 Liverpool"}},
		{"red card", []*ticker.Document{liveDoc(0, 0), liveDoc(0, 0, red)}, []string{"Red card: Hull City|Hull Defender 60' · Hull City 0-0 Liverpool"}},
		{"late winner", []*ticker.Document{liveDoc(0, 0), finalDoc(1, 0, wirtz)},
			[]string{"GOAL! Liverpool|Hull City 0-1 Liverpool · Florian Wirtz 23'", "Full time|Hull City 0-1 Liverpool"}},
		{"already finished", []*ticker.Document{finalDoc(1, 0, wirtz), finalDoc(1, 0, wirtz)}, nil},
		{"missed the match", []*ticker.Document{testDoc(), finalDoc(1, 0, wirtz)}, []string{"Full time|Hull City 0-1 Liverpool"}},
		// A failed poll shows up as a document without the match.
		{"gap during", []*ticker.Document{liveDoc(0, 0), testDoc(), liveDoc(1, 0, wirtz)}, []string{"GOAL! Liverpool|Hull City 0-1 Liverpool · Florian Wirtz 23'"}},
		{"gap after", []*ticker.Document{finalDoc(1, 0, wirtz), testDoc(), finalDoc(1, 0, wirtz)}, nil},
	}
	for _, c := range cases {
		var got []string
		m := send(model{notify: func(a alert) { got = append(got, a.title+"|"+a.body) }}, tea.WindowSizeMsg{Width: 120, Height: 40})
		for _, doc := range c.docs {
			got = nil
			next, cmd := m.Update(docMsg{doc: doc})
			m = next.(model)
			if cmd != nil {
				cmd()
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestApp_ToggleAlerts(t *testing.T) {
	var sent []alert
	var saved []bool
	m := loaded(120, 40)
	m.notify = func(a alert) { sent = append(sent, a) }
	m.saveAlerts = func(on bool) error { saved = append(saved, on); return nil }

	m = send(m, key("a"), key("enter"))
	if !m.alertsOff || !strings.Contains(m.View(), "match alerts off") {
		t.Errorf("alerts still on:\n%s", ansi.Strip(m.View()))
	}
	m = send(m, docMsg{doc: liveDoc(0, 0)})
	if next, cmd := m.Update(docMsg{doc: liveDoc(1, 0)}); cmd != nil || len(sent) != 0 || next.(model).notice != "match alerts off" {
		t.Errorf("alerted while off: %v", sent)
	}
	next, cmd := m.Update(key("enter"))
	cmd()
	if next.(model).alertsOff || len(sent) != 1 || !slices.Equal(saved, []bool{false, true}) {
		t.Errorf("turning on: sent %v, saved %v", sent, saved)
	}

	m.saveAlerts = func(bool) error { return errors.New("disk full") }
	if m = send(m, key("enter")); !strings.Contains(m.notice, "disk full") {
		t.Errorf("notice %q hides the failed save", m.notice)
	}
}

func TestApp_MuteMatch(t *testing.T) {
	var sent []alert
	var saved []string
	m := send(model{}, tea.WindowSizeMsg{Width: 160, Height: 40}, docMsg{doc: liveDoc(0, 0)})
	m.notify = func(a alert) { sent = append(sent, a) }
	m.saveMuted = func(ids []string) error { saved = ids; return nil }
	update := func(doc *ticker.Document) {
		t.Helper()
		sent = nil
		next, cmd := m.Update(docMsg{doc: doc})
		if m = next.(model); cmd != nil {
			cmd()
		}
	}

	// From Overview it's the match that's on.
	m = send(m, key("m"))
	if !slices.Equal(saved, []string{"50"}) || m.notice != "alerts off for Hull City v Liverpool" {
		t.Errorf("muting: saved %q, notice %q", saved, m.notice)
	}
	if update(liveDoc(1, 0)); len(sent) != 0 || strings.Contains(m.notice, "GOAL") {
		t.Errorf("alerted for a muted match: %v, notice %q", sent, m.notice)
	}
	// Unmuting resumes with what's new, not what was missed.
	m = send(m, key("enter"))
	if !strings.Contains(ansi.Strip(m.View()), "m unmute match") {
		t.Errorf("match page doesn't offer to unmute:\n%s", ansi.Strip(m.View()))
	}
	m = send(m, key("m"))
	if update(liveDoc(1, 0)); len(saved) != 0 || len(sent) != 0 {
		t.Errorf("unmuting: saved %q, sent %v", saved, sent)
	}
	if update(liveDoc(2, 0)); len(sent) != 1 {
		t.Errorf("no alert after unmuting: %v", sent)
	}

	// Muting one match leaves the others alone.
	m = send(m, key("esc"), key("m"))
	next := liveDoc(0, 0)
	next.Live.EventID = "51"
	if update(next); len(sent) != 1 || sent[0].title != "Kick-off" {
		t.Errorf("next match after a muted one: %v", sent)
	}

	m.saveMuted = func([]string) error { return errors.New("disk full") }
	if m = send(m, key("m")); !strings.Contains(m.notice, "disk full") {
		t.Errorf("notice %q hides the failed save", m.notice)
	}
}

func TestApp_MuteSelectedMatch(t *testing.T) {
	doc := testDoc()
	doc.Fixtures[0].EventID = "70"
	later := doc.Fixtures[0]
	later.EventID, later.Opponent, later.HomeAway = "71", "Everton", "home"
	doc.Fixtures = append(doc.Fixtures, later)
	m := send(model{}, tea.WindowSizeMsg{Width: 160, Height: 40}, docMsg{doc: doc})

	// With no match on, Overview mutes the next.
	if got := send(m, key("m")).muted; !slices.Equal(got, []string{"70"}) {
		t.Errorf("muted %q from Overview, want the next fixture", got)
	}
	m = send(m, key("4"), key("j"), key("m"))
	view := ansi.Strip(m.View())
	if !slices.Equal(m.muted, []string{"71"}) || strings.Count(view, "· muted") != 1 || !strings.Contains(view, "m unmute match") {
		t.Errorf("muted %q from Fixtures:\n%s", m.muted, view)
	}
	// Finished matches and other clubs' have no alerts.
	for _, keys := range [][]string{{"4", "G"}, {"5", "g"}} {
		n := send(m, key(keys[0]), key(keys[1]))
		if hint := n.muteHint(); hint != "" {
			t.Errorf("%v: offers %q", keys, hint)
		}
		if n = send(n, key("m")); !slices.Equal(n.muted, []string{"71"}) || n.notice == "" {
			t.Errorf("%v: muted %q, notice %q", keys, n.muted, n.notice)
		}
	}
	if send(m, key("a"), key("enter"), key("esc"), key("m")).notice != "unmuted Liverpool v Everton, but all alerts are off" {
		t.Error("unmuting with all alerts off doesn't say so")
	}
}

func TestApp_LiveMatchLog(t *testing.T) {
	m := send(model{}, tea.WindowSizeMsg{Width: 120, Height: 40}, docMsg{doc: liveDoc(1, 0)}, key("enter"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"Hull City 0-1 Liverpool ● live", "67'", "latest first"} {
		if !strings.Contains(view, want) {
			t.Errorf("live log missing %q:\n%s", want, view)
		}
	}
	if strings.Index(view, "Florian Wirtz") > strings.Index(view, "Early Booking") {
		t.Errorf("latest event is not first:\n%s", view)
	}

	// The open page follows the match to full time, in playing order.
	m = send(m, docMsg{doc: finalDoc(2, 0)})
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "Hull City 0-2 Liverpool") || strings.Contains(view, "live") ||
		strings.Index(view, "Florian Wirtz") < strings.Index(view, "Early Booking") {
		t.Errorf("after full time:\n%s", view)
	}

	// Without a match there's nothing to open from Overview.
	if m := send(loaded(120, 40), key("enter")); m.detail != nil {
		t.Error("enter opened something on an idle day")
	}
}

func TestApp_OpenLeagueMatchGoesLive(t *testing.T) {
	doc := testDoc()
	at := func(state string, home int) *ticker.Document {
		d := testDoc()
		match := ticker.LeagueMatch{EventID: "60", Home: "Team 1", Away: "Liverpool", HomeID: "101", AwayID: "364", KickoffUTC: "2026-12-26T15:00Z", State: state}
		if state != "pre" {
			zero := 0
			match.HomeScore, match.AwayScore, match.StatusDetail = &home, &zero, "10'"
			d.MatchReports = map[string]ticker.MatchReport{"60": {HomeAbbreviation: "TM1"}}
		}
		d.LeagueMatches = []ticker.LeagueMatch{match}
		return d
	}
	m := send(model{}, tea.WindowSizeMsg{Width: 120, Height: 40}, docMsg{doc: doc}, docMsg{doc: at("pre", 0)}, key("5"), key("enter"))
	if !strings.Contains(ansi.Strip(m.View()), "League avg") {
		t.Fatalf("no preview before kickoff:\n%s", ansi.Strip(m.View()))
	}
	if m.refreshInterval() != refreshEvery {
		t.Error("refreshing at the live rate before kickoff")
	}
	m = send(m, docMsg{doc: at("in", 1)})
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Team 1 1-0 Liverpool ● live") || !strings.Contains(view, "Nothing to report yet") {
		t.Errorf("open preview did not go live:\n%s", view)
	}
	if m.refreshInterval() != refreshLive {
		t.Error("not refreshing at the live rate")
	}
}
