package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

func f(v float64) *float64 { return &v }

// seasonDoc is testDoc with everything the player pages, charts and previews
// show.
func seasonDoc() *ticker.Document {
	doc := testDoc()
	doc.Players[1].ID = "9"
	liverpool := doc.Teams["364"]
	liverpool.Results = doc.Results
	doc.Teams["364"] = liverpool
	doc.PlayerPages = map[string]ticker.PlayerPage{"9": {
		Stats: []ticker.PlayerStatGroup{
			{Title: "Attack", Stats: []ticker.PlayerStat{{Label: "Shots", Value: "20", Rate: "2.22"}}},
			{Title: "Passing", Stats: []ticker.PlayerStat{{Label: "Passes completed", Value: "30/40", Rate: "75%"}}}},
		Competitions: []ticker.PlayerCompetition{{Name: "2026-27 Carabao Cup", Starts: 2, PlayerTotals: ticker.PlayerTotals{Goals: 4}}},
		Matches: []ticker.PlayerMatch{
			{Opponent: "Fulham", HomeAway: "away", Role: "Sub", KickoffUTC: "2026-12-19T15:00:00Z", Competition: "Premier League",
				Score: ticker.Score{Team: intPtr(1), Opponent: intPtr(2)}, PlayerTotals: ticker.PlayerTotals{Goals: 1, Shots: 3}},
			{Opponent: "Everton", HomeAway: "home", Role: "Unused", KickoffUTC: "2026-12-12T15:00:00Z"}},
	}}
	doc.Trends = map[string]ticker.Trend{
		"364": {Positions: []int{9, 11, 4}, Points: []int{1, 4, 7}, GoalsFor: []int{2, 4, 6}, GoalsAgainst: []int{2, 2, 3},
			ExpectedGoals: []*float64{f(1.5), f(1), nil}, ExpectedAgainst: []*float64{nil, nil, nil}},
		"101": {Positions: []int{1, 1}, Points: []int{3, 6}, GoalsFor: []int{2, 4}, GoalsAgainst: []int{0, 0}},
	}
	doc.Fixtures[0].EventID = "55"
	doc.HeadToHead = map[string][]ticker.Meeting{"55": {
		{KickoffUTC: "2017-02-04T15:00:00Z", Competition: "2016/2017 English Premier League", Home: "Hull City", Away: "Liverpool", HomeScore: 2}}}
	return doc
}

func seasonApp(width, height int) model {
	m := loaded(width, height)
	return send(m, docMsg{doc: seasonDoc()})
}

func TestApp_PlayerPage(t *testing.T) {
	m := send(seasonApp(120, 40), key("6"), key("enter"))
	if m.detail != nil || !strings.Contains(m.View(), "select a player") {
		t.Fatal("enter opened a player before one was selected")
	}
	m = send(m, key("j"), key("j"))
	if m.player != "9" {
		t.Fatalf("selected %q, want the second player", m.player)
	}
	if m = send(m, key("s"), key("s")); m.playerIndex() != 0 {
		t.Error("sorting by goals did not keep the player selected")
	}
	m = send(m, key("enter"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"18 Cody Gakpo", "Forward · 10 matches in the English Premier League, 9 started, 812 minutes",
		"L 1-2   at Fulham               Sub", "2026-27 Carabao Cup", "30/40      75%", "esc back"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	if m = send(m, key("esc")); m.detail != nil || m.player != "9" {
		t.Error("esc did not go back to the squad")
	}

	// From another club's page, which it goes back to.
	m = send(m, key("2"), key("g"), key("enter"), key("j"), key("enter"))
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "9 Other Striker") || !strings.Contains(view, "only collected for Liverpool's players") {
		t.Errorf("other club's player:\n%s", view)
	}
	if m = send(m, key("esc")); m.detail == nil || !m.detail.isTeamPage() {
		t.Error("esc did not go back to the club")
	}
	if m = send(m, key("esc")); m.detail != nil {
		t.Error("esc did not go back to the table")
	}
}

func TestApp_SquadSelectionScrolls(t *testing.T) {
	m := send(seasonApp(80, 12), key("6"))
	presses := 0
	for ; m.player == "" && presses < 50; presses++ {
		m = send(m, key("j"))
	}
	if presses < 2 || presses == 50 {
		t.Fatalf("a player was selected after %d presses; want scrolling first", presses)
	}
	if !strings.Contains(ansi.Strip(m.View()), "Florian Wirtz") {
		t.Error("the selected player is out of view")
	}
	// Up from the first player lets go and scrolls to the top.
	for range presses + 5 {
		m = send(m, key("k"))
	}
	if m.player != "" || m.offsets[tabTeamStats] != 0 {
		t.Errorf("player %q, offset %d after going up", m.player, m.offsets[tabTeamStats])
	}
}

func TestApp_Charts(t *testing.T) {
	m := send(seasonApp(140, 60), key("6"), key("c"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"Liverpool · match by match", "Position · 4th now, best 4th, worst 11th", "Points · 7 from 3",
		"● Liverpool   ○ Team 1 (1st)", "Goals · 6, 2.5 expected from the first 2", "Goals conceded · 3"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	// The position chart has a row per place: 4th after the third match.
	for _, line := range strings.Split(view, "\n") {
		if strings.HasPrefix(line, "  4") && strings.Index(line, "●") < 0 {
			t.Errorf("no mark in the row for 4th: %q", line)
		}
	}
	if m = send(m, key("esc")); m.detail != nil {
		t.Error("esc did not close the charts")
	}
	if m = send(seasonApp(100, 30), key("2"), key("j"), key("c")); m.detail != nil {
		t.Error("c opened charts from the table")
	}
	if m = send(loaded(100, 30), key("6"), key("c")); m.detail != nil || !strings.Contains(m.View(), "no charts") {
		t.Error("charts opened without data")
	}
}

func TestApp_PreviewShowsMeetingsAndForm(t *testing.T) {
	m := send(seasonApp(120, 40), key("4"), key("enter"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"Hull City v Liverpool", "Liverpool · last 1", "W 2-1   vs Tottenham Hotspur", "Last meetings", "Feb 4, 2017", "Hull City 2-0 Liverpool"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
}

func TestApp_NewPagesFitTheWindow(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {120, 30}, {80, 24}, {40, 12}, {12, 5}} {
		base := seasonApp(size[0], size[1])
		player := base
		player.openOver(detailView{teamID: "364", player: "9"})
		for name, m := range map[string]model{"charts": send(base, key("6"), key("c")), "player": player, "preview": send(base, key("4"), key("enter"))} {
			if m.detail == nil {
				t.Fatalf("%v %s: nothing opened", size, name)
			}
			for _, scroll := range []string{"g", "G"} {
				lines := strings.Split(send(m, key(scroll)).View(), "\n")
				if len(lines) != size[1] {
					t.Errorf("%v %s: %d lines", size, name, len(lines))
				}
				for _, line := range lines {
					if w := ansi.StringWidth(line); w > size[0] {
						t.Errorf("%v %s: line is %d wide: %q", size, name, w, ansi.Strip(line))
					}
				}
			}
		}
	}
}
