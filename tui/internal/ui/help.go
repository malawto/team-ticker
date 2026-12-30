package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// helpWidth keeps the help page's lines short enough to read comfortably.
const helpWidth = 84

type helpEntry struct{ term, text string }

type helpSection struct {
	title   string
	entries []helpEntry
	compact bool // one-line entries, which don't need space between them
}

var helpSections = []helpSection{
	{"Keys", []helpEntry{
		{"1-7, tab", "Switch tabs."},
		{"↑ ↓, PgUp PgDn", "Select or scroll; g and G go to the top and bottom."},
		{"enter, esc", "Open the selected match, club, player or story; go back."},
		{"c", "Team Stats or a club's page: its season in charts."},
		{"s", "Sort the squad; on League Stats, total or per game."},
		{"t", "News: your team's stories only, or all."},
		{"a, d", "Alerts and stream delay."},
		{"+, -", "Change the delay by a second."},
		{"m", "Mute alerts for a match, or unmute it."},
		{"r, q", "Refresh now; quit."},
	}, true},
	{"Stats", []helpEntry{
		{"Matches played", "How many matches the stats cover. The feed can add a match to them many hours after the table has it; a note says when one is missing."},
		{"Rank", "Place among the league's clubs by season total, or by percentage where there's no total. 1st is best: the fewest for goals conceded, fouls or cards, for example. = is a tie."},
		{"League avg", "The average of the league's clubs, per game or as a percentage. A green figure is better than it and a red one worse, also per game."},
		{"Expected goals", "How many goals the chances created would usually bring, judged by their quality. The feed gives an average per game; the total is worked out from it."},
		{"Big chances", "Chances a player would be expected to score, as judged by the feed."},
		{"Shot accuracy", "Shots on target as a share of all shots."},
		{"74/333 (22%)", "Completed out of attempted, for crosses, long balls and passes. Tackles are won out of attempted, and penalties scored out of taken."},
		{"Foul differential", "Fouls won minus fouls committed, so above zero is better."},
		{"Clean sheets", "Matches without conceding."},
		{"No better or worse", "Saves, interceptions and clearances rank the most first, but have no colour: a high figure can just mean a lot of defending."},
		{"Competitions", "Season stats count league matches only, not cups or Europe."},
	}, false},
	{"Players and charts", []helpEntry{
		{"Players", "On Team Stats and the clubs' pages, ↓ scrolls to the squad and then selects a player. Only your own team's players have their latest matches and detailed figures."},
		{"Per 90", "A player's figure for every 90 minutes played, so that substitutes compare fairly."},
		{"Position chart", "The club's place at the end of the day of each match, worked out from results. It leaves out any points deduction."},
		{"Goals charts", "Running totals: ● is the club's goals and ○ its expected goals. Above expected is good finishing, or luck."},
	}, false},
	{"Table and matches", []helpEntry{
		{"Pl W D L", "Played, won, drawn, lost. GF and GA are goals for and against, GD the difference."},
		{"Form", "The last five league results, the latest on the right."},
		{"Coloured bar", "Qualification or relegation places; the key is under the table."},
		{"● ▲ ▼", "While matches are on, the table is as it stands: ● is playing now, ▲ and ▼ are places gained and lost."},
		{"Match stats", "The better figure is green."},
		{"★", "A story about your team."},
	}, false},
	{"Delay", []helpEntry{
		{"Stream delay", "Keeps everything shown at least that far behind the backend's data, so it doesn't get ahead of your stream. It can be further behind, as the backend checks a live match every 15 seconds and the feed has a lag of its own."},
	}, false},
}

// aboutSection says where the data comes from.
func (m model) aboutSection() helpSection {
	entries := []helpEntry{
		{"team-ticker-view", strings.TrimSpace(m.version + " · github.com/malawto/team-ticker")},
		{"Your team", "Set in the backend, not here: TEAM_ID and LEAGUE in backend/.env. \"Choosing your team\" in the project's README has the steps."},
		{"ESPN", "Scores, fixtures, results, tables, lineups, game logs, team and player stats, and news. From site.api.espn.com and sports.core.api.espn.com."},
		{"BBC Sport", "News, from the RSS feeds at feeds.bbci.co.uk."},
		{"Worked out here", "The live table, form, charts, ranks, league averages, per-game figures and most percentages."},
		{"How fresh", "Your team's live match is checked every 15 seconds, and other league matches every minute while they're on. The table, news and your team's stats are checked every 10 minutes or so; other clubs' stats and players' minutes every hour. With no match on, the backend checks every 5 to 15 minutes."},
	}
	if m.doc != nil {
		showing := []string{}
		for _, s := range []string{m.doc.Team, m.doc.League} {
			if s != "" {
				showing = append(showing, s)
			}
		}
		if t, ok := parseUTC(m.doc.GeneratedAt); ok {
			showing = append(showing, "data from "+t.Local().Format(kickoffLayout))
		}
		entries = append(entries, helpEntry{"Showing", strings.Join(showing, " · ")})
	}
	return helpSection{"About", append(entries,
		helpEntry{"Unofficial", "Not connected with ESPN, the BBC, the league or any club. ESPN doesn't document these feeds, so they can change or stop without notice."}), false}
}

func (m model) helpLines() []string {
	const termWidth = 20
	width := min(m.width, helpWidth)
	var sections [][]string
	for _, s := range append(helpSections[:len(helpSections):len(helpSections)], m.aboutSection()) {
		rule := strings.Repeat("─", max(0, width-ansi.StringWidth(s.title)-1))
		lines := []string{todayLabelStyle.Render(s.title) + " " + dimStyle.Render(rule), ""}
		for n, e := range s.entries {
			if n > 0 && !s.compact {
				lines = append(lines, "")
			}
			for i, l := range wrap(e.text, width-termWidth-2) {
				term := ""
				if i == 0 {
					term = e.term
				}
				lines = append(lines, "  "+headingStyle.Render(padRight(term, termWidth))+l)
			}
		}
		sections = append(sections, lines)
	}
	return fit(joinSections(sections...), m.width)
}

// scrollHelp moves the help page, keeping it within its length.
func (m *model) scrollHelp(delta int) {
	last := len(m.helpLines()) - m.bodyHeight()
	m.helpOffset = max(0, min(m.helpOffset+delta, last))
}

// handleHelpKey is handleKey while the help page is open. It reports whether
// the key is dealt with; if not, it does what it does elsewhere.
func (m *model) handleHelpKey(msg tea.KeyMsg) bool {
	page := max(1, m.bodyHeight()-1)
	switch msg.String() {
	case "?", "esc", "backspace":
		m.help = false
	case "down", "j":
		m.scrollHelp(1)
	case "up", "k":
		m.scrollHelp(-1)
	case "pgdown", " ", "ctrl+d":
		m.scrollHelp(page)
	case "pgup", "ctrl+u":
		m.scrollHelp(-page)
	case "home", "g":
		m.scrollHelp(-1 << 20)
	case "end", "G":
		m.scrollHelp(1 << 20)
	case "1", "2", "3", "4", "5", "6", "7", "tab", "shift+tab", "left", "right", "h", "l", "a", "d":
		m.help = false
		return false
	case "q", "ctrl+c", "r", "+", "=", "-":
		return false
	}
	return true // nothing on the page to select, sort or mute
}
