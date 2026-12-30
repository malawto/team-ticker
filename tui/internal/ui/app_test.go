package ui

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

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
			{Home: "Everton", Away: "Liverpool", HomeID: "101", AwayID: "364", HomeScore: intPtr(0), AwayScore: intPtr(3), KickoffUTC: "2026-12-22T20:00Z", State: "in", StatusDetail: "67'", IsTeam: true},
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
	doc.SeasonStats[0].Stats = append(doc.SeasonStats[0].Stats, ticker.StatRow{Label: "Expected goals", Value: "28.1", PerGame: "1.75"})
	for i := 1; i <= 20; i++ {
		row := ticker.TableRow{Team: fmt.Sprintf("Team %d", i), TeamID: fmt.Sprint(100 + i), Position: i, Played: 16, Wins: 5, Form: "WWDLW"}
		switch i {
		case 2:
			row.Team, row.Zone = "Manchester City", "Champions League"
		case 4:
			row.Team, row.TeamID, row.IsTeam, row.Points = "Liverpool", "364", true, 29
		}
		doc.Standings = append(doc.Standings, row)
	}

	stats := func(goals, perGame, fouls float64) []ticker.StatGroup {
		return []ticker.StatGroup{
			{Title: "Attack", Stats: []ticker.StatRow{{Label: "Goals", Value: fmt.Sprint(goals), PerGame: fmt.Sprint(perGame), Number: &perGame, Better: "high"}}},
			{Title: "Discipline", Stats: []ticker.StatRow{{Label: "Fouls committed", Value: fmt.Sprint(fouls), PerGame: "x", Number: &fouls, Better: "low"}}},
		}
	}
	doc.Teams = map[string]ticker.TeamPage{
		"364": {Name: "Liverpool", Abbreviation: "LIV", SeasonStats: stats(23, 1.4, 13), Players: doc.Players},
		"101": {Name: "Team 1", Abbreviation: "TM1", SeasonStats: stats(30, 1.9, 11), Players: []ticker.Player{
			{Name: "Other Striker", Jersey: "9", Position: "F", Appearances: 12, Starts: 12, Goals: 9}}},
	}
	doc.LeagueAverages = stats(22, 1.38, 12)
	return doc
}

func TestApp_DrillDownsFitTheWindow(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {110, 30}, {80, 24}, {40, 12}, {12, 5}} {
		// Team 1, at the top of the table, and Everton v Liverpool, the last
		// match, both have pages.
		for tab, pick := range map[string]string{"2": "g", "5": "G"} {
			m := send(loaded(size[0], size[1]), key(tab), key(pick), key("enter"))
			if m.detail == nil {
				t.Fatalf("%v tab %s: enter opened nothing", size, tab)
			}
			for _, scroll := range []string{"g", "G"} {
				lines := strings.Split(send(m, key(scroll)).View(), "\n")
				if len(lines) != size[1] {
					t.Errorf("%v tab %s: %d lines", size, tab, len(lines))
				}
				for _, line := range lines {
					if w := ansi.StringWidth(line); w > size[0] {
						t.Errorf("%v tab %s: line is %d wide: %q", size, tab, w, ansi.Strip(line))
					}
				}
			}
		}
	}
}

func TestApp_TableOpensTeamPage(t *testing.T) {
	m := send(loaded(120, 60), key("2"))
	if m.tableIndex != 3 {
		t.Fatalf("table opened on row %d, want the team's row 3", m.tableIndex)
	}
	m = send(m, key("enter"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"Liverpool", "4th · 29 pts", "League avg", "1.38", "Squad · English Premier League only", "Cody Gakpo", "esc back"} {
		if !strings.Contains(view, want) {
			t.Errorf("team page missing %q:\n%s", want, view)
		}
	}
	if m = send(m, tea.KeyMsg{Type: tea.KeyEsc}); m.detail != nil || m.tab != tabTable {
		t.Error("esc did not go back to the table")
	}

	// Another club's squad has no minutes, so no Min column.
	m = send(m, key("g"), key("enter"))
	view = ansi.Strip(m.View())
	if !strings.Contains(view, "Other Striker") || strings.Contains(view, " Min ") {
		t.Errorf("Team 1 page:\n%s", view)
	}

	// A club the backend sent no page for.
	m = send(m, key("esc"), key("j"), key("enter"))
	if m.detail != nil || !strings.Contains(m.View(), "no stats for Manchester City yet") {
		t.Errorf("missing page: detail=%v\n%s", m.detail, ansi.Strip(m.View()))
	}
}

func TestTeamPageLines_Matches(t *testing.T) {
	doc := testDoc()
	page := doc.Teams["101"]
	page.Results = []ticker.Match{{Opponent: "Fulham", HomeAway: "away", Competition: "FA Cup",
		KickoffUTC: "2026-12-19T15:00Z", Score: &ticker.Score{Team: intPtr(2), Opponent: intPtr(1)}}}
	page.Fixtures = []ticker.Match{{Opponent: "Brentford", HomeAway: "home", Competition: "Premier League",
		KickoffUTC: "2027-01-02T15:00Z"}}
	doc.Teams["101"] = page

	find := func(lines []string, text string) int {
		for i, line := range lines {
			if strings.Contains(ansi.Strip(line), text) {
				return i
			}
		}
		t.Fatalf("missing %q:\n%s", text, ansi.Strip(strings.Join(lines, "\n")))
		return -1
	}
	wide := clubPage(doc, "101", 160)
	if find(wide, "Squad ·") != find(wide, "Last 1 · all competitions") {
		t.Error("matches aren't beside the squad in a wide window")
	}
	narrow := clubPage(doc, "101", 80)
	if find(narrow, "Next 1 · all competitions") >= find(narrow, "Squad ·") {
		t.Error("matches aren't above the squad in a narrow window")
	}
	for _, lines := range [][]string{wide, narrow} {
		find(lines, "W 2-1   at Fulham")
		find(lines, "vs Brentford")
	}

	// An older backend sends no matches.
	for _, line := range clubPage(testDoc(), "101", 160) {
		if strings.Contains(line, "all competitions") {
			t.Errorf("heading without matches: %q", ansi.Strip(line))
		}
	}
}

func TestApp_ScoresOpenComparison(t *testing.T) {
	m := send(loaded(100, 40), key("5"), key("G"), key("enter"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"Everton 0-3 Liverpool", "TM1", "LIV", "Position", "1.9", "1.4", "League avg", "Fouls committed"} {
		if !strings.Contains(view, want) {
			t.Errorf("comparison missing %q:\n%s", want, view)
		}
	}
	// Switching tabs closes it.
	if send(m, key("1")).detail != nil {
		t.Error("tab switch left the comparison open")
	}
	// A match without team pages says so.
	m = send(loaded(100, 40), key("5"), key("g"), key("enter"))
	if !strings.Contains(ansi.Strip(m.View()), "No season stats") {
		t.Errorf("no-stats comparison:\n%s", ansi.Strip(m.View()))
	}
}

func TestApp_RefreshKeepsSelectedTeam(t *testing.T) {
	m := send(loaded(120, 40), key("2"))
	doc := testDoc()
	doc.Standings[2], doc.Standings[3] = doc.Standings[3], doc.Standings[2]
	if m = send(m, docMsg{doc: doc}); m.tableIndex != 2 {
		t.Errorf("selection at %d after Liverpool moved to row 2", m.tableIndex)
	}
}

func TestBetter(t *testing.T) {
	n := func(f float64) *float64 { return &f }
	cases := []struct {
		a, b ticker.StatRow
		want int
	}{
		{ticker.StatRow{Number: n(2), Better: "high"}, ticker.StatRow{Number: n(1)}, 1},
		{ticker.StatRow{Number: n(2), Better: "low"}, ticker.StatRow{Number: n(1)}, -1},
		{ticker.StatRow{Number: n(2)}, ticker.StatRow{Number: n(1)}, 0},
		{ticker.StatRow{Number: n(2), Better: "high"}, ticker.StatRow{Number: n(2)}, 0},
		{ticker.StatRow{Better: "high"}, ticker.StatRow{Number: n(1)}, 0},
	}
	for _, c := range cases {
		if got := better(c.a, c.b); got != c.want {
			t.Errorf("better(%+v, %+v) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %s", n, got)
		}
	}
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
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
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

func clubPage(d *ticker.Document, teamID string, width int) []string {
	lines, _ := teamPageLines(d, teamID, width, 0, -1)
	return lines
}

func TestLeagueLines_BoxesToday(t *testing.T) {
	matches := testDoc().LeagueMatches
	second, _ := parseUTC(matches[1].KickoffUTC)
	for _, width := range []int{120, 80, 40} {
		lines, at, _ := leagueLines(matches, width, second, -1)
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
	lines, at, _ := leagueLines(gap, 80, second, -1)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "No league matches today") || at != 3 ||
		!strings.Contains(ansi.Strip(lines[at]), "Tuesday, December 22") {
		t.Errorf("empty today box at %d:\n%s", at, plain)
	}
}

// Figures that display the same are not highlighted, even when the
// unrounded numbers differ.
func TestCompareLines_NoHighlightForEqualLookingFigures(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(termenv.Ascii)

	doc := testDoc()
	a, b := 1.44, 1.38
	row := func(n *float64) []ticker.StatGroup {
		return []ticker.StatGroup{{Title: "Attack", Stats: []ticker.StatRow{{Label: "Goals", Value: "23", PerGame: "1.4", Number: n, Better: "high"}}}}
	}
	doc.Teams["364"] = ticker.TeamPage{Name: "Liverpool", Abbreviation: "LIV", SeasonStats: row(&a)}
	doc.Teams["101"] = ticker.TeamPage{Name: "Team 1", Abbreviation: "TM1", SeasonStats: row(&b)}
	match := doc.LeagueMatches[1]

	goals := func(lines []string) string {
		for _, line := range lines {
			if strings.HasPrefix(ansi.Strip(line), "Goals") {
				return line
			}
		}
		return ""
	}
	bold := regexp.MustCompile(`\x1b\[1[;m]`)
	if line := goals(compareLines(doc, match, 100)); line == "" || bold.MatchString(line) {
		t.Errorf("equal-looking figures highlighted: %q", line)
	}

	doc.Teams["101"].SeasonStats[0].Stats[0].PerGame = "1.3"
	if line := goals(compareLines(doc, match, 100)); !bold.MatchString(line) {
		t.Errorf("better figure not bold: %q", line)
	}
}

func TestRankText(t *testing.T) {
	teams := map[string]ticker.TeamPage{}
	row := func(n float64, better string) ticker.StatRow {
		return ticker.StatRow{Label: "X", Number: &n, Better: better}
	}
	set := func(better string, numbers ...float64) {
		clear(teams)
		for i, n := range numbers {
			teams[fmt.Sprint(i)] = ticker.TeamPage{SeasonStats: []ticker.StatGroup{{Title: "G", Stats: []ticker.StatRow{row(n, better)}}}}
		}
		// A club without the figure isn't counted.
		teams["none"] = ticker.TeamPage{SeasonStats: []ticker.StatGroup{{Title: "G", Stats: []ticker.StatRow{{Label: "X"}}}}}
	}
	for _, c := range []struct {
		better string
		n      float64
		want   string
	}{
		{"high", 5, "1st"}, {"high", 3, "=2nd"}, {"high", 1, "4th"},
		{"low", 1, "1st"}, {"low", 3, "=2nd"}, {"low", 5, "4th"},
		{"", 5, "1st"}, {"", 1, "4th"},
	} {
		set(c.better, 5, 3, 3, 1)
		if got := rankText(teams, "G", row(c.n, c.better)); got != c.want {
			t.Errorf("%q %v: got %q, want %q", c.better, c.n, got, c.want)
		}
	}
	if got := rankText(teams, "G", ticker.StatRow{Label: "X"}); got != "" {
		t.Errorf("no number: got %q", got)
	}
	set("high", 5)
	if got := rankText(teams, "G", row(5, "high")); got != "" {
		t.Errorf("only one club: got %q", got)
	}
}

func TestCompletionPercentages(t *testing.T) {
	doc := testDoc()
	group := func(value string, n float64) []ticker.StatGroup {
		return []ticker.StatGroup{{Title: "Possession", Stats: []ticker.StatRow{{Label: "Crosses completed", Value: value, Number: &n, Better: "high"}}}}
	}
	doc.Teams["364"] = ticker.TeamPage{Name: "Liverpool", Abbreviation: "LIV", SeasonStats: group("74/333", 22.222)}
	doc.Teams["101"] = ticker.TeamPage{Name: "Team 1", Abbreviation: "TM1", SeasonStats: group("65/250", 26)}
	doc.LeagueAverages = group("66/277", 23.655)
	page := strings.Join(clubPage(doc, "364", 100), "\n")
	for _, want := range []string{"74/333 (22%)", "2nd", "24%"} {
		if !strings.Contains(page, want) {
			t.Errorf("team page lacks %q:\n%s", want, page)
		}
	}
	match := ticker.LeagueMatch{Home: "Team 1", Away: "Liverpool", HomeID: "101", AwayID: "364", State: "pre"}
	compared := strings.Join(compareLines(doc, match, 100), "\n")
	for _, want := range []string{"65/250 (26%)", "74/333 (22%)"} {
		if !strings.Contains(compared, want) {
			t.Errorf("comparison lacks %q:\n%s", want, compared)
		}
	}
}

func TestApp_LeagueStats(t *testing.T) {
	m := send(loaded(100, 40), key("7"))
	view := ansi.Strip(m.View())
	for _, want := range []string{"7 League Stats", "Top scorers", "Top assists", "Fouls committed", "Erling Haaland"} {
		if !strings.Contains(view, want) {
			t.Errorf("league stats missing %q:\n%s", want, view)
		}
	}
	order := func(m model, first, second string) {
		t.Helper()
		// The first three lines are the banner and tab bar.
		body := strings.Join(strings.Split(ansi.Strip(m.View()), "\n")[3:], "\n")
		i, j := strings.Index(body, first), strings.Index(body, second)
		if i < 0 || j < 0 || i > j {
			t.Errorf("want %q before %q:\n%s", first, second, body)
		}
	}
	m = send(m, key("j"), key("j"))
	order(m, "Goals · highest first", "Team 1")
	order(m, "1st  Team 1", "2nd  Liverpool")
	order(m, "2nd  Liverpool", "League average")
	// Fewer fouls is better; the end key stops at the last category.
	m = send(m, key("G"))
	order(m, "Fouls committed · lowest first", "1st  Team 1")
	if m.categoryIndex != 3 {
		t.Errorf("last category is %d", m.categoryIndex)
	}

	// Too short for the ranking: paging scrolls it, and changing category
	// goes back to the top.
	m = send(loaded(60, 7), key("7"), key("G"), key("pgdown"))
	if m.offsets[tabLeagueStats] == 0 || m.categoryIndex != 3 {
		t.Errorf("paging: offset %d, category %d", m.offsets[tabLeagueStats], m.categoryIndex)
	}
	if m = send(m, key("k")); m.offsets[tabLeagueStats] != 0 || m.categoryIndex != 2 {
		t.Errorf("after k: offset %d, category %d", m.offsets[tabLeagueStats], m.categoryIndex)
	}

	// An older backend sends neither leaders nor other clubs.
	empty := testDoc()
	empty.Leaders, empty.Teams = ticker.Leaders{}, nil
	if m = send(m, docMsg{doc: empty}, key("j")); !strings.Contains(m.View(), "Nothing here yet") {
		t.Errorf("empty league stats:\n%s", ansi.Strip(m.View()))
	}
}

func TestApp_LeagueStatsByTotalOrPerGame(t *testing.T) {
	// Liverpool have more shots, but from more matches.
	doc := testDoc()
	doc.Leaders = ticker.Leaders{Goals: []ticker.Leader{{Player: "Scorer", Value: 9}}}
	groups := func(value, perGame string, rate, accuracy float64) []ticker.StatGroup {
		return []ticker.StatGroup{{Title: "Attack", Stats: []ticker.StatRow{
			{Label: "Shots", Value: value, PerGame: perGame, Number: &rate, Better: "high"},
			{Label: "Shot accuracy", Value: "30%", Number: &accuracy, Better: "high"},
		}}}
	}
	doc.Teams = map[string]ticker.TeamPage{
		"364": {Name: "Liverpool", SeasonStats: groups("102", "6.0", 6, 30.1)},
		"101": {Name: "Team 1", SeasonStats: groups("99", "6.2", 6.188, 30.4)},
	}
	doc.LeagueAverages = groups("100", "6.1", 6.1, 30.2)
	m := send(loaded(80, 24), docMsg{doc: doc}, key("7"))
	expect := func(wants ...string) {
		t.Helper()
		view := ansi.Strip(m.View())
		for _, want := range wants {
			if !strings.Contains(view, want) {
				t.Errorf("lacks %q:\n%s", want, view)
			}
		}
	}
	// Club pages and Team Stats rank by total too.
	for id, want := range map[string]string{"364": "1st", "101": "2nd"} {
		for _, line := range clubPage(doc, id, 100) {
			if line = ansi.Strip(line); strings.HasPrefix(line, "Shots ") && !strings.Contains(line, want) {
				t.Errorf("club %s: want %s in %q", id, want, line)
			}
		}
	}
	m = send(m, key("s"))
	expect("players are ranked by total only")
	m = send(m, key("j"))
	expect("Ranked by total · press s for per game", "1st  Liverpool", "2nd  Team 1", "s total/per game")
	m = send(m, key("s"))
	expect("Ranked per game · press s for total", "1st  Team 1", "2nd  Liverpool")
	m = send(m, key("j"), key("s"))
	expect("Ranked by percentage", "1st  Team 1", "Shot accuracy is ranked by percentage only")
	m = send(m, key("k"), key("s"))
	expect("Ranked by total", "1st  Liverpool")
}

func TestApp_AllTabsNamedIn80Columns(t *testing.T) {
	bar := ansi.Strip(loaded(80, 24).tabBar())
	if ansi.StringWidth(bar) > 80 || !strings.Contains(bar, "7 League Stats") {
		t.Errorf("tab bar %d wide: %q", ansi.StringWidth(bar), bar)
	}
}

func reportDoc() *ticker.Document {
	doc := testDoc()
	doc.LeagueMatches = append(doc.LeagueMatches, ticker.LeagueMatch{EventID: "9", Home: "Liverpool", Away: "Team 1",
		HomeID: "364", AwayID: "101", HomeScore: intPtr(2), AwayScore: intPtr(1), KickoffUTC: "2026-12-23T20:00Z", State: "post"})
	doc.Fixtures = append(doc.Fixtures, ticker.Match{EventID: "11", Opponent: "Team 1", OpponentID: "101", HomeAway: "away", KickoffUTC: "2027-01-09T15:00Z"})
	doc.Results = []ticker.Match{
		{EventID: "8", Opponent: "Team 1", OpponentID: "101", HomeAway: "away", KickoffUTC: "2026-12-19T17:30Z", Score: &ticker.Score{Team: intPtr(1), Opponent: intPtr(1)}},
		{EventID: "7", Opponent: "Wrexham", HomeAway: "home", KickoffUTC: "2026-12-12T17:30Z", Score: &ticker.Score{Team: intPtr(3), Opponent: intPtr(0)}},
	}
	attendance := 60261
	report := ticker.MatchReport{
		Competition: "Premier League", StatusDetail: "FT", HomeAbbreviation: "LIV", AwayAbbreviation: "TM1",
		Venue: "Anfield", Attendance: &attendance, Referee: "A Referee",
		Events: []ticker.ReportEvent{
			{Kind: "goal", Clock: "12'", Side: "home", Player: "Florian Wirtz", OtherPlayer: "Cody Gakpo", HomeScore: 1},
			{Kind: "half_time", Clock: "45'", HomeScore: 1},
			{Kind: "own_goal", Clock: "50'", Side: "away", Player: "Joe Gomez", HomeScore: 1, AwayScore: 1},
			{Kind: "substitution", Clock: "60'", Side: "away", Player: "On Player", OtherPlayer: "Off Player", HomeScore: 1, AwayScore: 1},
			{Kind: "from_the_future", Player: "Nobody"},
			{Kind: "penalty", Clock: "90'+2'", Side: "home", Player: "Cody Gakpo", HomeScore: 2, AwayScore: 1},
		},
		Stats: []ticker.ReportStat{{Label: "Passes completed", Home: "370/440 (84%)", Away: "222/293 (76%)", Ahead: "home"}},
	}
	shootout := report
	shootout.Shootout = &ticker.Shootout{Home: 5, Away: 6}
	doc.MatchReports = map[string]ticker.MatchReport{"9": report, "8": shootout}
	return doc
}

func TestApp_FinishedMatchOpensReport(t *testing.T) {
	for _, width := range []int{130, 80} {
		m := send(model{}, tea.WindowSizeMsg{Width: width, Height: 40}, docMsg{doc: reportDoc()}, key("5"), key("G"), key("enter"))
		view := ansi.Strip(m.View())
		for _, want := range []string{"Liverpool 2-1 Team 1", "Anfield · attendance 60,261", "referee A Referee",
			"Goal 1-0       Florian Wirtz, assist Cody Gakpo", "Half-time 1-0", "Own goal 1-1   Joe Gomez",
			"On Player for Off Player", "Penalty 2-1", "370/440 (84%)"} {
			if !strings.Contains(strings.Join(strings.Fields(view), " "), strings.Join(strings.Fields(want), " ")) {
				t.Errorf("width %d: report missing %q:\n%s", width, want, view)
			}
		}
		if strings.Contains(view, "Nobody") || strings.Contains(view, "League avg") {
			t.Errorf("width %d: unexpected content:\n%s", width, view)
		}
	}
}

func TestApp_FixturesOpenMatches(t *testing.T) {
	for _, width := range []int{160, 90} {
		start := send(model{}, tea.WindowSizeMsg{Width: width, Height: 40}, docMsg{doc: reportDoc()}, key("4"))
		cases := []struct {
			row  int
			want string
		}{
			{0, "no league stats for Hull City"},
			{1, "Team 1 v Liverpool"}, // an upcoming match compares season stats
			{2, "Team 1 1-1 Liverpool (5-6 on penalties)"},
			{3, "no report for this match"},
		}
		for _, c := range cases {
			m := start
			for range c.row {
				m = send(m, key("j"))
			}
			if view := ansi.Strip(send(m, key("enter")).View()); !strings.Contains(view, c.want) {
				t.Errorf("width %d row %d: want %q:\n%s", width, c.row, c.want, view)
			}
		}
	}

	// The selection follows its match from upcoming to results.
	m := send(model{}, tea.WindowSizeMsg{Width: 90, Height: 40}, docMsg{doc: reportDoc()}, key("4"), key("j"))
	doc := reportDoc()
	played := doc.Fixtures[1]
	played.Score = &ticker.Score{Team: intPtr(0), Opponent: intPtr(0)}
	doc.Fixtures, doc.Results = doc.Fixtures[:1], append([]ticker.Match{played}, doc.Results...)
	doc.Results = append([]ticker.Match{{EventID: "12", Opponent: "No Score"}}, doc.Results...)
	if m = send(m, docMsg{doc: doc}); ownMatches(m.doc)[m.fixtureIndex].EventID != "11" {
		t.Errorf("selection moved to %d", m.fixtureIndex)
	}
}

func TestApp_FixturesSelectionStaysVisible(t *testing.T) {
	doc := reportDoc()
	for i := range 15 {
		doc.Fixtures = append(doc.Fixtures, ticker.Match{EventID: fmt.Sprint(100 + i), Opponent: fmt.Sprintf("Opponent %d", i), KickoffUTC: "2027-02-01T15:00Z"})
	}
	m := send(model{}, tea.WindowSizeMsg{Width: 80, Height: 12}, docMsg{doc: doc}, key("4"))
	own := ownMatches(doc)
	for i := range own {
		if view := ansi.Strip(m.View()); m.fixtureIndex != i || !strings.Contains(view, own[i].Opponent) {
			t.Fatalf("row %d (%s) not visible at index %d:\n%s", i, own[i].Opponent, m.fixtureIndex, view)
		}
		m = send(m, key("j"))
	}
	if view := ansi.Strip(send(m, key("g")).View()); !strings.Contains(view, "Upcoming") {
		t.Errorf("heading hidden at the top:\n%s", view)
	}
}

func TestReportStatLines_BetterFigureIsGreen(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(termenv.Ascii)

	lines := reportStatLines(ticker.MatchReport{Stats: []ticker.ReportStat{
		{Label: "Shots", Home: "11", Away: "16", Ahead: "away"},
		{Label: "Fouls committed", Home: "8", Away: "12", Ahead: "home"},
		{Label: "Saves", Home: "4", Away: "3"},
	}})
	for i, want := range []struct{ green, plain string }{{"16", "11"}, {"8", "12"}, {"", "4"}} {
		line := lines[i+1] // after the header
		if want.green != "" && !strings.Contains(line, winStyle.Render(want.green)) {
			t.Errorf("%q is not green: %q", want.green, line)
		}
		if strings.Contains(line, winStyle.Render(want.plain)) {
			t.Errorf("%q is green: %q", want.plain, line)
		}
	}
}

func TestApp_FooterShowsVersion(t *testing.T) {
	m := loaded(120, 24)
	m.version = "1.2.3"
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, "q quit  ") || !strings.HasSuffix(last, "  v1.2.3") || ansi.StringWidth(last) != 120 {
		t.Errorf("footer: %q", last)
	}
	// Too narrow: the keys keep their place and the version is left out.
	m = send(m, tea.WindowSizeMsg{Width: 40, Height: 24})
	if view := ansi.Strip(m.View()); strings.Contains(view, "v1.2") {
		t.Errorf("version squeezed in:\n%s", view)
	}
}

func TestApp_OverviewShowsTheFullMatchStats(t *testing.T) {
	doc := testDoc()
	doc.Mode = "matchday"
	doc.Matchday = &ticker.Matchday{EventID: "50", Opponent: "Hull City", HomeAway: "away",
		FinalScore: &ticker.Score{Team: intPtr(1), Opponent: intPtr(1)},
		Stats:      []ticker.MatchStat{{Label: "On target", Team: "7", Opponent: "3"}}}
	report := ticker.MatchReport{HomeAbbreviation: "HUL", AwayAbbreviation: "LIV", Stats: []ticker.ReportStat{
		{Label: "Shots", Home: "11", Away: "21", Ahead: "away"},
		{Label: "Clearances", Home: "35", Away: "27"},
		{Label: "Tackles won", Home: "10/20 (50%)", Away: "8/11 (73%)", Ahead: "away"},
	}}
	doc.MatchReports = map[string]ticker.MatchReport{"50": report}
	overview := func(width int) string {
		view := ansi.Strip(send(model{}, tea.WindowSizeMsg{Width: width, Height: 60}, docMsg{doc: doc}).View())
		lines := strings.Split(view, "\n")
		for i, line := range lines {
			lines[i] = strings.Join(strings.Fields(line), " ")
		}
		return strings.Join(lines, "\n")
	}
	// The team's own figures come first, though it was away.
	for width, wants := range map[int][]string{
		120: {"LIV HUL LIV HUL", "Shots 21 11 Tackles won 8/11 (73%) 10/20 (50%)", "Clearances 27 35"},
		106: {"\nLIV HUL\n", "\nShots 21 11\n", "\nTackles won 8/11 (73%) 10/20 (50%)\n"},
	} {
		view := overview(width)
		for _, want := range wants {
			if !strings.Contains(view, want) {
				t.Errorf("width %d lacks %q:\n%s", width, want, view)
			}
		}
	}
	if report.Stats[0].Home != "11" {
		t.Error("the report itself was changed")
	}
	doc.MatchReports = nil // not there yet
	if view := overview(120); !strings.Contains(view, "7 On target 3") {
		t.Errorf("without a report:\n%s", view)
	}
}

func TestApp_MatchesPlayed(t *testing.T) {
	doc := testDoc()
	doc.Standings[3].Played = 17
	doc.LiveTable = nil
	m := send(loaded(100, 50), docMsg{doc: doc}, key("6"))
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Liverpool season · English Premier League only · 17 matches played") {
		t.Errorf("team stats:\n%s", view)
	}
	if page := ansi.Strip(strings.Join(clubPage(doc, "101", 100), "\n")); !strings.Contains(page, "only · 16 matches played") {
		t.Errorf("club page:\n%s", page)
	}
	m = send(m, key("7"), key("j"), key("j"))
	view := strings.Join(strings.Fields(ansi.Strip(m.View())), " ")
	for _, want := range []string{"Team Pl Total Per game", "Liverpool 17 23 1.4", "Team 1 16 30 1.9"} {
		if !strings.Contains(view, want) {
			t.Errorf("league stats lack %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "hasn't added") {
		t.Errorf("nothing is missing:\n%s", view)
	}

	// ESPN's stats can lack a match that the table has.
	page := doc.Teams["364"]
	page.StatsPlayed = 16
	doc.Teams["364"] = page
	m = send(m, docMsg{doc: doc})
	view = strings.Join(strings.Fields(ansi.Strip(m.View())), " ")
	for _, want := range []string{"Liverpool 16 23 1.4", "Feed hasn't added 1 club's latest match"} {
		if !strings.Contains(view, want) {
			t.Errorf("league stats lack %q:\n%s", want, view)
		}
	}
	m = send(m, key("6"))
	for _, want := range []string{"only · 16 of 17 matches", "Feed hasn't added the latest match to these stats yet."} {
		if view := ansi.Strip(m.View()); !strings.Contains(view, want) {
			t.Errorf("team stats lack %q:\n%s", want, view)
		}
	}
}

func TestApp_Help(t *testing.T) {
	m := loaded(80, 24)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "? help") {
		t.Errorf("no hint:\n%s", view)
	}
	m = send(m, key("6"), key("?"))
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Keys") || !strings.Contains(view, "esc close") {
		t.Errorf("help:\n%s", view)
	}
	page := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	for _, want := range []string{"Foul differential", "Expected goals", "About", "TEAM_ID and LEAGUE", "ESPN", "BBC Sport", "Unofficial", "Liverpool · English Premier League"} {
		if !strings.Contains(page, want) {
			t.Errorf("help lacks %q:\n%s", want, page)
		}
	}
	m = send(m, key("G"))
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Unofficial") {
		t.Errorf("end of help:\n%s", view)
	}
	// Making the window taller can't leave it scrolled past the end.
	if view := ansi.Strip(send(m, tea.WindowSizeMsg{Width: 80, Height: 200}).View()); !strings.Contains(view, "Keys") {
		t.Errorf("taller window:\n%s", view)
	}
	// Keys for the tab beneath do nothing, and closing goes back to it.
	sorted := m.playerSort
	if m = send(m, key("s"), key("?")); m.help || m.tab != tabTeamStats || m.playerSort != sorted {
		t.Errorf("closed: help %v, tab %d, sort %d", m.help, m.tab, m.playerSort)
	}
	if m = send(m, key("?"), key("2")); m.help || m.tab != tabTable {
		t.Errorf("after 2: help %v, tab %d", m.help, m.tab)
	}
	if m = send(m, key("?"), key("a")); m.help || m.panel == nil {
		t.Errorf("after a: help %v, panel %v", m.help, m.panel)
	}
	for _, line := range strings.Split(send(loaded(50, 20), key("?")).View(), "\n") {
		if ansi.StringWidth(line) > 50 {
			t.Errorf("too wide: %q", ansi.Strip(line))
		}
	}
	// It works before there's any data.
	if view := ansi.Strip(send(model{}, tea.WindowSizeMsg{Width: 80, Height: 24}, key("?")).View()); !strings.Contains(view, "Keys") {
		t.Errorf("without data:\n%s", view)
	}
}
