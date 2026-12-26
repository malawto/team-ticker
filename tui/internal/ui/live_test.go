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

func TestApp_AlertDelay(t *testing.T) {
	var sent []alert
	var saved time.Duration
	m := send(model{}, tea.WindowSizeMsg{Width: 160, Height: 40}, docMsg{doc: liveDoc(0, 0)})
	m.notify = func(a alert) { sent = append(sent, a) }
	m.saveDelay = func(d time.Duration) error { saved = d; return nil }

	m = send(m, key("d"))
	if saved != 15*time.Second || m.alertDelay != saved || m.notice != "alerts held back 15s" {
		t.Errorf("first d: delay %v, saved %v, notice %q", m.alertDelay, saved, m.notice)
	}
	if view := ansi.Strip(m.View()); !strings.Contains(view, "d delay 15s") {
		t.Errorf("footer doesn't show the delay:\n%s", view)
	}

	// A goal is neither shown nor sent until the delay is up.
	m.alertDelay = time.Millisecond
	goal := func(m model, us int) (model, tea.Msg) {
		t.Helper()
		m.notice = ""
		next, cmd := m.Update(docMsg{doc: liveDoc(us, 0)})
		if cmd == nil || len(sent) != 0 || next.(model).notice != "" {
			t.Fatalf("goal not held back: sent %v, notice %q", sent, next.(model).notice)
		}
		return next.(model), cmd()
	}
	m, due := goal(m, 1)
	next, cmd := m.Update(due)
	if cmd == nil || !strings.Contains(next.(model).notice, "GOAL!") {
		t.Fatalf("nothing shown once due: %q", next.(model).notice)
	}
	if cmd(); len(sent) != 1 {
		t.Errorf("sent %v once due", sent)
	}

	// Muting the match meanwhile drops it.
	sent = nil
	m, due = goal(next.(model), 2)
	if _, cmd := send(m, key("m")).Update(due); cmd != nil {
		t.Error("held-back alert got past muting")
	}

	// After the longest comes none; a delay set by hand moves to the next up.
	for was, want := range map[time.Duration]time.Duration{3 * time.Minute: 0, 20 * time.Second: 30 * time.Second, time.Hour: 0} {
		m.alertDelay = was
		if got := send(m, key("d")).alertDelay; got != want {
			t.Errorf("d after %v: %v, want %v", was, got, want)
		}
	}
	m.saveDelay = func(time.Duration) error { return errors.New("disk full") }
	if m = send(m, key("d")); !strings.Contains(m.notice, "disk full") {
		t.Errorf("notice %q hides the failed save", m.notice)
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
		// Not held back, whatever the delay.
		m := send(model{muted: c.muted, alertDelay: time.Hour, notify: func(a alert) { got = append(got, a.title+"|"+a.body) }},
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
