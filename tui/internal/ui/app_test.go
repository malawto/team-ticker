package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

func testDoc() *ticker.Document {
	now := time.Now().UTC()
	doc := &ticker.Document{
		Mode:   "idle",
		Idle:   &ticker.Idle{},
		Team:   "Liverpool",
		League: "English Premier League",
		Fixtures: []ticker.Match{{
			Opponent: "Hull City", HomeAway: "away", Competition: "Premier League",
			KickoffUTC: now.Add(50 * time.Hour).Format("2006-01-02T15:04Z"),
		}},
		Results: []ticker.Match{{
			Opponent: "Tottenham Hotspur", HomeAway: "home", KickoffUTC: "2026-12-19T17:30Z",
			Score: &ticker.Score{Team: intPtr(2), Opponent: intPtr(1)},
		}},
		LeagueMatches: []ticker.LeagueMatch{
			{Home: "Chelsea", Away: "Aston Villa", KickoffUTC: "2026-12-21T20:00Z", State: "pre"},
			{Home: "Everton", Away: "Liverpool", HomeScore: intPtr(0), AwayScore: intPtr(3), KickoffUTC: "2026-12-22T20:00Z", State: "in", StatusDetail: "67'", IsTeam: true},
		},
		News: []ticker.NewsItem{
			{Title: "General story", Source: "BBC", URL: "https://example.com/1", Summary: "General summary"},
			{Title: "Liverpool sign keeper", Source: "ESPN", URL: "https://example.com/2", Summary: "Keeper summary", IsTeam: true},
		},
		Players: []ticker.Player{
			{Name: "Florian Wirtz", Jersey: "7", Position: "M", Appearances: 16, Starts: 16, Goals: 3, Assists: 6},
			{Name: "Cody Gakpo", Jersey: "18", Position: "F", Appearances: 10, Starts: 9, Minutes: ptr(812), Goals: 5, Assists: 3},
		},
		Leaders: ticker.Leaders{
			Goals:   []ticker.Leader{{Player: "Erling Haaland", Team: "Manchester City", Value: 15, Matches: intPtr(16)}},
			Assists: []ticker.Leader{{Player: "Florian Wirtz", Team: "Liverpool", Value: 6, IsTeam: true}},
		},
		GeneratedAt: now.Format(time.RFC3339),
	}
	doc.SeasonStats = []ticker.StatGroup{{Title: "Attack"}, {Title: "Defence"}}
	doc.SeasonStats[0].Stats = append(doc.SeasonStats[0].Stats, struct {
		Label   string `json:"label"`
		Value   string `json:"value"`
		PerGame string `json:"per_game"`
	}{"Expected goals", "28.1", "1.75"})
	for i := 1; i <= 20; i++ {
		row := ticker.TableRow{Team: fmt.Sprintf("Team %d", i), Position: i, Played: 16, Wins: 5, Form: "WWDLW"}
		switch i {
		case 2:
			row.Team, row.Zone = "Manchester City", "Champions League"
		case 4:
			row.Team, row.IsTeam = "Liverpool", true
		}
		doc.Standings = append(doc.Standings, row)
	}
	return doc
}

func send(m model, msgs ...tea.Msg) model {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	return m
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func loaded(width, height int) model {
	return send(model{}, tea.WindowSizeMsg{Width: width, Height: height}, docMsg{doc: testDoc()})
}

func TestApp_EveryTabFitsTheWindow(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {110, 30}, {80, 24}, {40, 12}, {12, 5}} {
		for tab := range tabNames {
			m := send(loaded(size[0], size[1]), key(fmt.Sprint(tab+1)), key("G"))
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size[1] {
				t.Errorf("%v %s: %d lines", size, tabNames[tab], len(lines))
			}
			for _, line := range lines {
				if w := ansi.StringWidth(line); w > size[0] {
					t.Errorf("%v %s: line is %d wide: %q", size, tabNames[tab], w, line)
				}
			}
		}
	}
}

func TestApp_TabContents(t *testing.T) {
	for tab, want := range []string{"Next: at Hull City", "Champions League", "General summary", "Tottenham Hotspur", "0-3", "Expected goals"} {
		m := send(loaded(120, 40), key(fmt.Sprint(tab+1)))
		if view := ansi.Strip(m.View()); !strings.Contains(view, want) {
			t.Errorf("%s tab missing %q:\n%s", tabNames[tab], want, view)
		}
	}
}

func TestApp_ScrollStopsAtTheEnd(t *testing.T) {
	m := send(loaded(80, 14), key("2"), key("G"))
	if !strings.Contains(m.View(), "Team 20") {
		t.Errorf("last row not visible after G:\n%s", m.View())
	}
	if again := send(m, key("j")); again.offsets != m.offsets {
		t.Error("scrolled past the end")
	}
}

func TestApp_NewsSelectionFilterAndOpen(t *testing.T) {
	m := loaded(100, 30)
	var opened string
	m.open = func(url string) error { opened = url; return nil }

	m = send(m, key("3"), key("t"))
	if view := m.View(); strings.Contains(view, "General story") {
		t.Errorf("team filter kept general news:\n%s", view)
	}
	_, cmd := m.Update(key("enter"))
	cmd()
	if opened != "https://example.com/2" {
		t.Errorf("opened %q", opened)
	}
}

func TestApp_RefreshKeepsSelectedStory(t *testing.T) {
	m := send(loaded(100, 30), key("3"), key("j"))
	doc := testDoc()
	doc.News = append([]ticker.NewsItem{{Title: "Breaking"}}, doc.News...)
	m = send(m, docMsg{doc: doc})
	if got := m.news()[m.newsIndex].Title; got != "Liverpool sign keeper" {
		t.Errorf("selection moved to %q", got)
	}
}

func TestApp_FailedRefreshKeepsData(t *testing.T) {
	m := send(loaded(100, 30), docMsg{err: errors.New("boom")})
	view := m.View()
	if !strings.Contains(view, "Hull City") || !strings.Contains(view, "refresh failed") {
		t.Errorf("view after failed refresh:\n%s", view)
	}
}

func TestApp_FirstFetchFails(t *testing.T) {
	m := send(model{}, tea.WindowSizeMsg{Width: 80, Height: 24}, docMsg{err: errors.New("boom")})
	if !strings.Contains(m.View(), "boom") {
		t.Errorf("error not shown:\n%s", m.View())
	}
}

func TestOpenInBrowser_RejectsNonWebURLs(t *testing.T) {
	for _, url := range []string{"", "file:///etc/passwd", "--help"} {
		if openInBrowser(url) == nil {
			t.Errorf("openInBrowser(%q) was allowed", url)
		}
	}
}

func TestTodayOffset(t *testing.T) {
	matches := testDoc().LeagueMatches
	second, _ := parseUTC(matches[1].KickoffUTC)
	// First day's heading and match, plus the blank line before the next day.
	if got := todayOffset(matches, second); got != 3 {
		t.Errorf("todayOffset = %d, want 3", got)
	}
	if got := todayOffset(matches, second.Add(-72*time.Hour)); got != 0 {
		t.Errorf("todayOffset before any match = %d, want 0", got)
	}
}

func TestTeamFirst(t *testing.T) {
	news := teamFirst(testDoc().News)
	if news[0].Title != "Liverpool sign keeper" || len(news) != 2 {
		t.Errorf("teamFirst = %+v", news)
	}
}

func TestApp_StatsSortCycles(t *testing.T) {
	m := send(loaded(120, 60), key("6"))
	view := ansi.Strip(m.View())
	// Wirtz is also among the assist leaders further down, so compare where
	// each name first appears.
	first := func(view string) string {
		if strings.Index(view, "Cody Gakpo") < strings.Index(view, "Florian Wirtz") {
			return "Gakpo"
		}
		return "Wirtz"
	}
	if got := first(view); got != "Wirtz" || !strings.Contains(view, "sorted by apps") || !strings.Contains(view, "Liverpool season · English Premier League only") ||
		!strings.Contains(view, "Squad · English Premier League only · sorted by apps") {
		t.Errorf("default sort put %s first", got)
	}
	m = send(m, key("s"))
	if view := ansi.Strip(m.View()); first(view) != "Gakpo" || !strings.Contains(view, "sorted by minutes") ||
		!strings.Contains(view, " 812") || !strings.Contains(view, "–") {
		t.Errorf("minutes sort:\n%s", view)
	}
	m = send(m, key("s"))
	if view := ansi.Strip(m.View()); first(view) != "Gakpo" || !strings.Contains(view, "sorted by goals") {
		t.Errorf("goals sort:\n%s", view)
	}
	if send(m, key("s"), key("s"), key("s"), key("s")).playerSort != 0 {
		t.Error("sort did not wrap around")
	}
}

func TestMatchStatLines(t *testing.T) {
	lines := matchStatLines([]ticker.MatchStat{{Label: "Possession", Team: "57%", Opponent: "43%"}})
	if len(lines) != 2 || strings.Join(strings.Fields(ansi.Strip(lines[1])), " ") != "57% Possession 43%" {
		t.Errorf("matchStatLines = %q", lines)
	}
	if matchStatLines(nil) != nil {
		t.Error("expected no lines without stats")
	}
}

func ptr(n int) *int { return &n }

func TestLeagueLines_BoxesToday(t *testing.T) {
	matches := testDoc().LeagueMatches
	second, _ := parseUTC(matches[1].KickoffUTC)
	for _, width := range []int{120, 80, 40} {
		lines, at := leagueLines(matches, width, second)
		plain := ansi.Strip(strings.Join(lines, "\n"))
		if !strings.HasPrefix(ansi.Strip(lines[at]), "╭─ Today · ") || !strings.Contains(plain, "╰") {
			t.Errorf("width %d: no box at line %d:\n%s", width, at, plain)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Errorf("width %d: line too wide: %q", width, ansi.Strip(line))
			}
		}
	}

	// A day without matches still gets an empty box, in date order.
	gap := []ticker.LeagueMatch{matches[0], matches[1]}
	gap[1].KickoffUTC = "2026-12-23T20:00Z"
	lines, at := leagueLines(gap, 80, second)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "No league matches today") || at != 3 ||
		!strings.Contains(ansi.Strip(lines[at]), "Tuesday, December 22") {
		t.Errorf("empty today box at %d:\n%s", at, plain)
	}
}
