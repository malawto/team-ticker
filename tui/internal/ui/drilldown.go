package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// detailView is a page opened from a tab: a club's stats from the table, or
// a match's report or head-to-head comparison from the scores or fixtures;
// or from a club's stats, one of its players or its charts.
type detailView struct {
	teamID string              // set for a team page, a player's or charts
	player string              // set for a player's page, see playerKey
	trends bool                // set for charts
	match  *ticker.LeagueMatch // set for a comparison

	back       *detailView // the page to go back to, if not the tab
	backOffset int
}

func (v *detailView) isTeamPage() bool { return v.teamID != "" && v.player == "" && !v.trends }

// openOver opens a page that goes back to the current one, if there is one.
func (m *model) openOver(v detailView) {
	v.back, v.backOffset = m.detail, m.detailOffset
	m.detail, m.detailOffset = &v, 0
}

// closeDetail goes back to the page or tab the open page came from.
func (m *model) closeDetail() {
	if m.detail != nil {
		m.detail, m.detailOffset = m.detail.back, m.detail.backOffset
	}
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

func standingFor(d *ticker.Document, teamID string) (ticker.TableRow, bool) {
	for _, r := range d.Standings {
		if r.TeamID != "" && r.TeamID == teamID {
			return r, true
		}
	}
	return ticker.TableRow{}, false
}

// standingText is e.g. "4th · 29 pts · +7 GD · form DWLDW".
func standingText(r ticker.TableRow) string {
	text := fmt.Sprintf("%s · %d pts · %s GD", ordinal(r.Position), r.Points, goalDifference(r.GoalDifference))
	if r.Form != "" {
		text += " · form " + formText(r.Form)
	}
	return text
}

// minMatchesWidth is the least room for a club's matches beside its squad:
// enough for the kick-off and most of the opponent's name.
const minMatchesWidth = 44

// teamPageLines is one club's page: where it stands, its season stats
// with league ranks and averages, its squad, and its last and next matches.
// Those go to the right of the squad, or above it in a narrow window, where
// they'd be hard to find below such a long list. The player at index selected
// (-1 for none) is highlighted; firstPlayer is the line of the first.
func teamPageLines(d *ticker.Document, teamID string, width, sortBy, selected int) (lines []string, firstPlayer int) {
	page, ok := d.Teams[teamID]
	if !ok {
		return []string{dimStyle.Render("No stats for this team yet.")}, 0
	}
	var top []string
	if row, ok := standingFor(d, teamID); ok {
		top = []string{standingText(row)}
	}
	only := leagueOnly(d)
	head := joinSections(
		section(page.Name, top),
		section("Season · "+only+playedText(d, teamID), seasonBlock(d, teamID, page.SeasonStats, width)),
	)
	squad := section("Squad · "+only+" · sorted by "+playerSorts[sortBy].name, squadLines(page.Players, width, sortBy, selected))
	matches := func(width int) []string {
		return joinSections(
			section(fmt.Sprintf("Last %d · all competitions", len(page.Results)), resultLines(page.Results, width)),
			section(fmt.Sprintf("Next %d · all competitions", len(page.Fixtures)), fixtureLines(page.Fixtures, width, nil)),
		)
	}

	squadWidth := 0
	for _, line := range squad {
		squadWidth = max(squadWidth, ansi.StringWidth(line))
	}
	right := width - squadWidth - 3 // the gap columns leaves
	if len(squad) == 0 || right < minMatchesWidth {
		lines = joinSections(head, matches(width), squad)
		return lines, len(lines) - len(squad) + squadHeadings
	}
	beside := matches(right)
	if len(beside) == 0 {
		lines = joinSections(head, squad)
		return lines, len(lines) - len(squad) + squadHeadings
	}
	both := columns(squad, beside, squadWidth)
	lines = joinSections(head, both)
	return lines, len(lines) - len(both) + squadHeadings
}

// compareLines puts two clubs' season stats side by side, bolding the
// better of each, with the league average alongside.
func compareLines(d *ticker.Document, match ticker.LeagueMatch, width int) []string {
	home, okHome := d.Teams[match.HomeID]
	away, okAway := d.Teams[match.AwayID]

	title := match.Home + " v " + match.Away
	if match.State != "pre" {
		title = fmt.Sprintf("%s %s-%s %s", match.Home, scoreText(match.HomeScore), scoreText(match.AwayScore), match.Away)
	}
	when := localKickoff(match.KickoffUTC)
	if match.State != "pre" && match.StatusDetail != "" {
		when = match.StatusDetail
	}
	head := []string{dimStyle.Render(when)}
	if lineups := lineupLines(d.MatchReports[match.EventID], width); len(lineups) > 0 {
		head = append(append(head, ""), section("Lineups", lineups)...)
	}
	if preview := previewLines(d, match, width); match.State == "pre" && len(preview) > 0 {
		head = append(append(head, ""), preview...)
	}
	if !okHome || !okAway {
		return section(title, append(head, "", dimStyle.Render("No season stats for one of these teams yet.")))
	}

	const labelWidth = 24
	colWidth := 10
	// With room, completed/attempted figures get their percentage too.
	withPercent := width >= labelWidth+3*14+1
	if withPercent {
		colWidth = 14
	}
	showAverage := len(d.LeagueAverages) > 0 && width >= labelWidth+3*colWidth+1
	abbreviation := func(p ticker.TeamPage) string {
		if p.Abbreviation != "" {
			return p.Abbreviation
		}
		return p.Name
	}
	row := func(label, a, b, avg string) string {
		line := padRight(label, labelWidth) + padLeft(a, colWidth) + padLeft(b, colWidth)
		if showAverage {
			line += dimStyle.Render(padLeft(avg, colWidth+1))
		}
		return line
	}
	header := func(title string) string {
		avg := ""
		if showAverage {
			avg = "League avg"
		}
		return dimStyle.Render(row(title, abbreviation(home), abbreviation(away), avg))
	}

	var sections [][]string
	homeRow, okHomeRow := standingFor(d, match.HomeID)
	awayRow, okAwayRow := standingFor(d, match.AwayID)
	if okHomeRow && okAwayRow {
		bold := func(a, b int, lowWins bool, format func(int) string) (string, string) {
			x, y := format(a), format(b)
			switch {
			case a == b:
				return x, y
			case (a < b) == lowWins:
				return scoreStyle.Render(x), y
			default:
				return x, scoreStyle.Render(y)
			}
		}
		plain := func(n int) string { return fmt.Sprint(n) }
		pos1, pos2 := bold(homeRow.Position, awayRow.Position, true, ordinal)
		pts1, pts2 := bold(homeRow.Points, awayRow.Points, false, plain)
		gd1, gd2 := bold(homeRow.GoalDifference, awayRow.GoalDifference, false, goalDifference)
		table := []string{header("Table"), row("Position", pos1, pos2, ""), row("Points", pts1, pts2, ""),
			row("Goal difference", gd1, gd2, "")}
		if homeRow.Form != "" || awayRow.Form != "" {
			table = append(table, padRight("Form", labelWidth)+padLeft(formText(homeRow.Form), colWidth)+
				padLeft(formText(awayRow.Form), colWidth))
		}
		sections = append(sections, table)
	}

	for _, g := range home.SeasonStats {
		lines := []string{header(g.Title)}
		for _, a := range g.Stats {
			b, ok := findStat(away.SeasonStats, g.Title, a.Label)
			if !ok {
				continue
			}
			x, y := shown(a), shown(b)
			// Figures that read the same aren't told apart by rounding error.
			switch better(a, b) * btoi(x != y) {
			case 1:
				x = scoreStyle.Render(x)
			case -1:
				y = scoreStyle.Render(y)
			}
			if withPercent {
				x, y = withPercentage(x, a), withPercentage(y, b)
			}
			avg, okAvg := findStat(d.LeagueAverages, g.Title, a.Label)
			lines = append(lines, row(a.Label, x, y, averageText(avg, okAvg)))
		}
		if len(lines) > 1 {
			sections = append(sections, lines)
		}
	}
	note := dimStyle.Render("Per game unless a percentage or ratio. " + strings.TrimSuffix(leagueOnly(d), " only") +
		" matches only; the better figure is bold.")
	return section(title, append(append(head, ""), fit(append(joinSections(sections...), "", note), width)...))
}

// shown is a figure in comparable form: per game where there is one, so
// teams with a game in hand compare fairly, otherwise the value itself.
func shown(s ticker.StatRow) string {
	if s.PerGame != "" {
		return s.PerGame
	}
	return s.Value
}

func withPercentage(text string, s ticker.StatRow) string {
	if pct := percentText(s); pct != "" {
		return text + " (" + pct + ")"
	}
	return text
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
