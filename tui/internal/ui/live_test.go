package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// asOf is doc as the backend wrote it that long ago.
func asOf(doc *ticker.Document, ago time.Duration) *ticker.Document {
	doc.GeneratedAt = time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)
	return doc
}

func TestApp_DelayHoldsBackScreenAndAlerts(t *testing.T) {
	var sent []alert
	m := send(model{delay: 37 * time.Second, notify: func(a alert) { sent = append(sent, a) }},
		tea.WindowSizeMsg{Width: 160, Height: 40}, docMsg{doc: asOf(liveDoc(0, 0), time.Minute)})
	if m.doc == nil {
		t.Fatal("data older than the delay was held back")
	}
	update := func(msg tea.Msg) {
		t.Helper()
		next, cmd := m.Update(msg)
		m = next.(model)
		if len(m.held) == 0 && cmd != nil { // else it's a timer
			cmd()
		}
	}
	goal := asOf(liveDoc(1, 0), 20*time.Second)
	update(docMsg{doc: goal})
	update(docMsg{doc: goal}) // fetched again
	update(releaseMsg{})      // early
	if *m.doc.Live.Score.Team != 0 || len(sent) != 0 || m.notice != "" || len(m.held) != 1 {
		t.Fatalf("goal got ahead of the delay: sent %v, notice %q, %d held", sent, m.notice, len(m.held))
	}
	// The 20 seconds it took to arrive count towards the delay.
	m.delay = 21 * time.Second
	if update(releaseMsg{}); len(sent) != 0 {
		t.Fatal("released a second early")
	}
	m.delay = 20 * time.Second
	if update(releaseMsg{}); *m.doc.Live.Score.Team != 1 || len(sent) != 1 || !strings.Contains(m.notice, "GOAL!") {
		t.Fatalf("goal not shown once due: sent %v, notice %q", sent, m.notice)
	}

	// Shortening the delay shows everything now due, in order.
	sent, m.delay = nil, time.Hour
	update(docMsg{doc: asOf(liveDoc(2, 0), 9*time.Second)})
	update(docMsg{doc: asOf(liveDoc(2, 1), 5*time.Second)})
	if len(m.held) != 2 || len(sent) != 0 {
		t.Fatalf("%d held, sent %v", len(m.held), sent)
	}
	m = send(m, key("d"), key("0"), key("enter"))
	if len(m.held) != 0 || *m.doc.Live.Score.Team != 2 || *m.doc.Live.Score.Opponent != 1 {
		t.Errorf("after removing the delay: %d held, score %d-%d", len(m.held), *m.doc.Live.Score.Team, *m.doc.Live.Score.Opponent)
	}
}

func TestApp_DelayOnStartingUp(t *testing.T) {
	start := func(doc *ticker.Document) model {
		return send(model{delay: 37 * time.Second}, tea.WindowSizeMsg{Width: 120, Height: 30}, docMsg{doc: asOf(doc, 5*time.Second)})
	}
	m := start(liveDoc(1, 0))
	if view := ansi.Strip(m.View()); m.doc != nil || !strings.Contains(view, "37s old") {
		t.Errorf("gave the score away on starting up:\n%s", view)
	}
	if m.refreshInterval() != refreshLive {
		t.Error("not refreshing at the live rate while holding a live match back")
	}
	if start(testDoc()).doc == nil {
		t.Error("held back a day without a match")
	}
}

func TestApp_AlertsPanel(t *testing.T) {
	var saved []time.Duration
	m := send(model{}, tea.WindowSizeMsg{Width: 120, Height: 30}, docMsg{doc: asOf(liveDoc(0, 0), time.Hour)})
	m.saveDelay = func(d time.Duration) error { saved = append(saved, d); return nil }
	screen := func() string { return ansi.Strip(m.View()) }
	expect := func(when string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(screen(), want) {
				t.Errorf("%s: missing %q:\n%s", when, want, screen())
			}
		}
	}

	expect("before", "alerts on · a to change")
	m = send(m, key("a"))
	expect("open", "Stream delay", "All alerts", "This match", "Hull City v Liverpool · enter to mute")

	// Typing isn't applied until enter, and doesn't switch tabs.
	m = send(m, key("3"), key("7"))
	if len(saved) != 0 || m.delay != 0 || m.tab != tabOverview {
		t.Errorf("applied while typing: %v, tab %d", saved, m.tab)
	}
	expect("typing", "37_")
	m = send(m, key("enter"))
	expect("set", "alerts on · 37s behind")
	if quick := send(m, key("42"), key("enter")); quick.delay != 42*time.Second || quick.alertsOff {
		t.Errorf("42 typed quickly: delay %v, alerts off %v", quick.delay, quick.alertsOff)
	}
	saved = saved[:1]
	m = send(m, key("h"), key("l"), key("l"))
	if want := []time.Duration{37 * time.Second, 36 * time.Second, 37 * time.Second, 38 * time.Second}; !slices.Equal(saved, want) {
		t.Errorf("saved %v, want %v", saved, want)
	}
	// esc cancels typing, then closes.
	m = send(m, key("9"), key("esc"))
	if m.panel == nil || m.delay != 38*time.Second {
		t.Errorf("esc while typing: panel %v, delay %v", m.panel, m.delay)
	}

	// Mute the match, then turn everything off.
	m = send(m, key("j"), key("j"), key("enter"))
	if !slices.Equal(m.muted, []string{"50"}) {
		t.Errorf("muted %q", m.muted)
	}
	expect("muted", "enter to unmute", "match muted · 38s behind")
	m = send(m, key("k"), key("enter"))
	expect("off", "alerts off · 38s behind")
	if m = send(m, key("esc")); m.panel != nil {
		t.Error("esc did not close the panel")
	}

	// From any tab.
	m = send(m, key("2"), key("+"), key("-"), key("-"))
	if m.delay != 37*time.Second || m.notice != "scores and alerts 37s behind" {
		t.Errorf("nudged to %v, notice %q", m.delay, m.notice)
	}
	m.delay = 0
	if m = send(m, key("-")); m.delay != 0 {
		t.Errorf("delay went to %v", m.delay)
	}
	m.saveDelay = func(time.Duration) error { return errors.New("disk full") }
	if m = send(m, key("+")); !strings.Contains(m.notice, "disk full") {
		t.Errorf("notice %q hides the failed save", m.notice)
	}

	// With another club's match selected, the panel offers the team's own.
	m = send(m, key("5"), key("g"), key("a"))
	expect("from Scores", "Hull City v Liverpool · enter to unmute")
}

func TestApp_PanelFitsTheWindow(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {80, 24}, {40, 12}, {12, 5}} {
		lines := strings.Split(send(loaded(size[0], size[1]), key("a")).View(), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > size[0] {
				t.Errorf("%v: too wide: %q", size, ansi.Strip(line))
			}
		}
	}
}

// lineupDoc has Liverpool's next match, away at Hull City, about to start.
func lineupDoc(home, away []ticker.LineupPlayer) *ticker.Document {
	doc := testDoc()
	doc.Fixtures[0].EventID = "50"
	if home != nil || away != nil {
		doc.MatchReports = map[string]ticker.MatchReport{"50": {HomeAbbreviation: "HUL", AwayAbbreviation: "LIV",
			Lineups: &ticker.Lineups{Home: ticker.Lineup{Starters: home}, Away: ticker.Lineup{Formation: "4-3-3", Starters: away,
				Bench: []ticker.LineupPlayer{{Name: "Federico Chiesa", Jersey: "14"}}}}}}
	}
	return doc
}

func TestLineupAlert(t *testing.T) {
	hull := []ticker.LineupPlayer{{Name: "Hull Keeper", Jersey: "1", Position: "G"}}
	ours := []ticker.LineupPlayer{{Name: "Alisson Becker", Jersey: "1", Position: "G"}, {Name: "Joe Gomez", Jersey: "2", Position: "CD-R"}}
	want := []string{"Lineup: Liverpool at Hull City|4-3-3 · Alisson Becker, Joe Gomez"}
	for _, c := range []struct {
		name  string
		muted []string
		docs  []*ticker.Document
		want  []string // for the last document
	}{
		{"announced", nil, []*ticker.Document{lineupDoc(nil, nil), lineupDoc(hull, ours)}, want},
		{"only once", nil, []*ticker.Document{lineupDoc(nil, nil), lineupDoc(hull, ours), lineupDoc(nil, nil), lineupDoc(hull, ours)}, nil},
		{"theirs first", nil, []*ticker.Document{lineupDoc(nil, nil), lineupDoc(hull, nil)}, nil},
		{"then ours", nil, []*ticker.Document{lineupDoc(nil, nil), lineupDoc(hull, nil), lineupDoc(hull, ours)}, want},
		{"starting up", nil, []*ticker.Document{lineupDoc(hull, ours), lineupDoc(hull, ours)}, nil},
		{"muted", []string{"50"}, []*ticker.Document{lineupDoc(nil, nil), lineupDoc(hull, ours)}, nil},
	} {
		var got []string
		m := send(model{muted: c.muted, notify: func(a alert) { got = append(got, a.title+"|"+a.body) }},
			tea.WindowSizeMsg{Width: 120, Height: 40})
		for _, doc := range c.docs {
			got = nil
			next, cmd := m.Update(docMsg{doc: doc})
			if m = next.(model); cmd != nil {
				cmd()
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestApp_Lineups(t *testing.T) {
	ours := []ticker.LineupPlayer{{Name: "Alisson Becker", Jersey: "1", Position: "G"}}
	for _, width := range []int{120, 60, 30} {
		// Before kick-off, from Overview and from Fixtures.
		for _, tab := range []string{"1", "4"} {
			m := send(model{}, tea.WindowSizeMsg{Width: width, Height: 60}, docMsg{doc: lineupDoc(nil, ours)}, key(tab), key("enter"))
			view := ansi.Strip(m.View())
			for _, want := range []string{"Lineups", "LIV 4-3-3", "Alisson Becker", "Federico Chiesa", "Not announced yet."} {
				if !strings.Contains(view, want) {
					t.Errorf("width %d, tab %s: missing %q:\n%s", width, tab, want, view)
				}
			}
		}
	}
	// During the match, under the log.
	doc := liveDoc(1, 0)
	report := doc.MatchReports["50"]
	report.Lineups = lineupDoc(nil, ours).MatchReports["50"].Lineups
	doc.MatchReports["50"] = report
	view := ansi.Strip(send(model{}, tea.WindowSizeMsg{Width: 120, Height: 60}, docMsg{doc: doc}, key("enter")).View())
	if log, lineup := strings.Index(view, "Game log"), strings.Index(view, "Lineups"); log < 0 || lineup < log {
		t.Errorf("lineups not under the log:\n%s", view)
	}
	// Until one is out there's nothing to open from Overview.
	if m := send(model{}, tea.WindowSizeMsg{Width: 120, Height: 40}, docMsg{doc: lineupDoc(nil, nil)}, key("enter")); m.detail != nil {
		t.Error("enter opened a match without lineups from Overview")
	}
}

func TestApp_LiveTable(t *testing.T) {
	doc := testDoc()
	live := slices.Clone(doc.Standings)
	live[2], live[3] = live[3], live[2] // Liverpool go third
	live[2].Position, live[2].Change, live[2].Playing, live[2].Points = 3, 1, true, 32
	live[3].Position, live[3].Change = 4, -1
	doc.LiveTable = live

	for _, width := range []int{120, 80, 50} {
		m := send(model{}, tea.WindowSizeMsg{Width: width, Height: 40}, docMsg{doc: testDoc()}, key("2"), docMsg{doc: doc})
		if m.tableIndex != 2 {
			t.Errorf("width %d: selection at %d, want Liverpool's new row 2", width, m.tableIndex)
		}
		for name, m := range map[string]model{"selected": m, "not selected": send(m, key("g"))} {
			view := ansi.Strip(m.View())
			for _, want := range []string{"as it stands", "3 ●▲1  Liverpool", "4  ▼1  Team 3", "32"} {
				if !strings.Contains(view, want) {
					t.Errorf("width %d, %s: missing %q:\n%s", width, name, want, view)
				}
			}
			for _, line := range strings.Split(view, "\n") {
				if ansi.StringWidth(line) > width {
					t.Errorf("width %d: %q is too wide", width, line)
				}
			}
		}
		if m = send(m, key("enter")); m.detail == nil || m.detail.teamID != "364" {
			t.Errorf("width %d: enter did not open Liverpool", width)
		}
	}
	// Back to the published standings afterwards.
	view := ansi.Strip(send(model{}, tea.WindowSizeMsg{Width: 120, Height: 40}, docMsg{doc: doc}, docMsg{doc: testDoc()}, key("2")).View())
	if strings.Contains(view, "as it stands") || strings.ContainsAny(view, "▲▼●") {
		t.Errorf("live marks left over:\n%s", view)
	}
}
