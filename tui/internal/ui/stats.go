package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// playerSort is a column the squad table can be ordered by. columns are
// the headers highlighted while it's in use.
type playerSort struct {
	name    string
	columns []string
	key     func(ticker.Player) int
}

var playerSorts = []playerSort{
	{"apps", []string{"Apps"}, func(p ticker.Player) int { return p.Appearances }},
	{"minutes", []string{"Min"}, func(p ticker.Player) int { return deref(p.Minutes) }},
	{"goals", []string{"G"}, func(p ticker.Player) int { return p.Goals }},
	{"assists", []string{"A"}, func(p ticker.Player) int { return p.Assists }},
	{"shots", []string{"Sh"}, func(p ticker.Player) int { return p.Shots }},
	{"cards", []string{"YC", "RC"}, func(p ticker.Player) int { return p.YellowCards + 2*p.RedCards }},
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// squadHeadings is the lines above the first player in a squad section.
const squadHeadings = 2

// statsLines is the team stats tab: season numbers and the squad, with the
// player at index selected (-1 for none) highlighted. firstPlayer is the line
// of the first.
func statsLines(d *ticker.Document, width, sortBy, selected int) (lines []string, firstPlayer int) {
	only, name, own := leagueOnly(d), "Season", ownTeamID(d)
	if d.Team != "" {
		name = d.Team + " season"
	}
	title := name + " · " + only + playedText(d, own)
	season := seasonBlock(d, own, d.SeasonStats, width)

	squad := section("Squad · "+only+" · sorted by "+playerSorts[sortBy].name, squadLines(d.Players, width, sortBy, selected))
	lines = joinSections(section(title, season), squad)
	return lines, len(lines) - len(squad) + squadHeadings
}

// leagueOnly qualifies season stats: ESPN's team and player season stats
// cover the league only, not cups or Europe.
func leagueOnly(d *ticker.Document) string {
	if d.League != "" {
		return d.League + " only"
	}
	return "league only"
}

// statsPlayed is how many matches a club's season stats cover, and how many
// it has played by the table. Either is 0 if unknown.
func statsPlayed(d *ticker.Document, teamID string) (covered, played int) {
	if row, ok := standingFor(d, teamID); ok {
		played = row.Played
	}
	if covered = d.Teams[teamID].StatsPlayed; covered == 0 {
		covered = played // an older backend
	}
	return covered, played
}

// playedText adds the matches a club's stats cover to a season heading.
func playedText(d *ticker.Document, teamID string) string {
	covered, played := statsPlayed(d, teamID)
	switch {
	case covered == 0:
		return ""
	case covered < played:
		return fmt.Sprintf(" · %d of %d matches", covered, played)
	case covered == 1:
		return " · 1 match played"
	}
	return fmt.Sprintf(" · %d matches played", covered)
}

// seasonBlock lays out a club's season stat groups, in two columns when there's room.
func seasonBlock(d *ticker.Document, teamID string, groups []ticker.StatGroup, width int) []string {
	need := 110
	if len(d.LeagueAverages) > 0 || len(d.Teams) > 1 {
		need = 2*statGroupWidth + 3
	}
	var lines []string
	if width >= need && len(groups) > 1 {
		half := (len(groups) + 1) / 2
		colWidth := (width - 3) / 2
		lines = columns(statGroupLines(d, groups[:half], colWidth),
			statGroupLines(d, groups[half:], colWidth), colWidth)
	} else {
		lines = statGroupLines(d, groups, width)
	}
	if covered, played := statsPlayed(d, teamID); len(lines) > 0 && covered < played {
		lines = append(lines, "")
		for _, l := range wrap("Feed hasn't added the latest match to these stats yet.", width) {
			lines = append(lines, warnStyle.Render(l))
		}
	}
	if len(lines) > 0 && len(d.Teams) > 1 {
		note := "Rank is by total or percentage, 1st being best (most, for saves, interceptions and clearances); = is a tie. League averages and colours are per game."
		lines = append(lines, "")
		for _, l := range wrap(note, width) {
			lines = append(lines, dimStyle.Render(l))
		}
	}
	return lines
}

// Stat group column widths, and their total with every column shown.
const (
	statLabelWidth   = 23
	statValueWidth   = 9
	statPerGameWidth = 9
	statRankWidth    = 6
	statAverageWidth = 11
	statGroupWidth   = statLabelWidth + statValueWidth + statPerGameWidth + statRankWidth + statAverageWidth
)

// statGroupLines shows each figure with its per-game rate (or percentage)
// and, when known, its league rank and the league average; a figure better
// than average is green, worse is red.
func statGroupLines(d *ticker.Document, groups []ticker.StatGroup, width int) []string {
	averages, ranked := d.LeagueAverages, len(d.Teams) > 1
	var sections [][]string
	for _, g := range groups {
		head := padRight(g.Title, statLabelWidth) + padLeft("Total", statValueWidth) + padLeft("Per game", statPerGameWidth)
		if ranked {
			head += padLeft("Rank", statRankWidth)
		}
		if len(averages) > 0 {
			head += padLeft("League avg", statAverageWidth)
		}
		lines := []string{dimStyle.Render(head)}
		for _, s := range g.Stats {
			value := padLeft(s.Value, statValueWidth)
			avg, ok := findStat(averages, g.Title, s.Label)
			if ok && averageText(s, true) != averageText(avg, true) {
				switch better(s, avg) {
				case 1:
					value = winStyle.Render(value)
				case -1:
					value = lossStyle.Render(value)
				}
			}
			line := padRight(s.Label, statLabelWidth) + value + dimStyle.Render(perGameText(s))
			if ranked {
				line += padLeft(rankText(d.Teams, g.Title, s), statRankWidth)
			}
			if len(averages) > 0 {
				line += dimStyle.Render(padLeft(averageText(avg, ok), statAverageWidth))
			}
			lines = append(lines, line)
		}
		sections = append(sections, lines)
	}
	return fit(joinSections(sections...), width)
}

// percentText is the success rate of a completed/attempted figure that's
// shown with one, e.g. "22%" for 74/333 crosses, or "" for other figures.
func percentText(s ticker.StatRow) string {
	switch s.Label {
	case "Crosses completed", "Long balls completed":
		if s.Number != nil {
			return fmt.Sprintf("%.0f%%", *s.Number)
		}
	}
	return ""
}

// perGameText fills the per-game column, which holds the percentage for
// figures that have one.
func perGameText(s ticker.StatRow) string {
	if pct := percentText(s); pct != "" {
		return padRight(" ("+pct+")", statPerGameWidth)
	}
	return padLeft(s.PerGame, statPerGameWidth)
}

// rankText is where a figure's total (or percentage) stands among the
// league's clubs, e.g. "3rd",
// or "=3rd" when level with another. Where neither direction is better, the
// highest ranks first. It's "" when the figure can't be compared.
func rankText(teams map[string]ticker.TeamPage, title string, s ticker.StatRow) string {
	var numbers []float64
	for _, t := range teams {
		if other, ok := findStat(t.SeasonStats, title, s.Label); ok {
			if n := totalOf(other); n != nil {
				numbers = append(numbers, *n)
			}
		}
	}
	return rankAmong(numbers, totalOf(s), s.Better)
}

// rankAmong is rankText for one of the clubs' numbers.
func rankAmong(numbers []float64, n *float64, better string) string {
	if n == nil || len(numbers) < 2 {
		return ""
	}
	rank, level := 1, 0
	for _, other := range numbers {
		switch {
		case other == *n:
			level++ // includes the club itself
		case (other < *n) == (better == "low"):
			rank++
		}
	}
	if level > 1 {
		return "=" + ordinal(rank)
	}
	return ordinal(rank)
}

// averageText is a league average in comparable form, or "" when missing.
func averageText(avg ticker.StatRow, ok bool) string {
	if !ok {
		return ""
	}
	if pct := percentText(avg); pct != "" {
		return pct
	}
	return shown(avg)
}

func findStat(groups []ticker.StatGroup, title, label string) (ticker.StatRow, bool) {
	for _, g := range groups {
		if g.Title != title {
			continue
		}
		for _, s := range g.Stats {
			if s.Label == label {
				return s, true
			}
		}
	}
	return ticker.StatRow{}, false
}

// better is 1 when a beats b, -1 when b beats a, and 0 when they're level,
// neither direction is better, or either lacks a comparable number.
func better(a, b ticker.StatRow) int {
	if a.Number == nil || b.Number == nil || *a.Number == *b.Number {
		return 0
	}
	higher := *a.Number > *b.Number
	switch a.Better {
	case "high":
	case "low":
		higher = !higher
	default:
		return 0
	}
	if higher {
		return 1
	}
	return -1
}

func squadLines(players []ticker.Player, width, sortBy, selected int) []string {
	if len(players) == 0 {
		return nil
	}
	sorted := sortedPlayers(players, sortBy)

	// A squad column: header, width, and the value for one player.
	type column struct {
		header string
		width  int
		wide   bool // shown only when there's room
		value  func(ticker.Player) string
	}
	all := []column{
		{"Apps", 5, false, func(p ticker.Player) string { return fmt.Sprint(p.Appearances) }},
		{"St", 4, false, func(p ticker.Player) string { return fmt.Sprint(p.Starts) }},
		{"Min", 6, false, func(p ticker.Player) string {
			if p.Minutes == nil {
				return "–"
			}
			return fmt.Sprint(*p.Minutes)
		}},
		{"G", 4, false, func(p ticker.Player) string { return fmt.Sprint(p.Goals) }},
		{"A", 4, false, func(p ticker.Player) string { return fmt.Sprint(p.Assists) }},
		{"Sh", 5, true, func(p ticker.Player) string { return fmt.Sprint(p.Shots) }},
		{"SoT", 5, true, func(p ticker.Player) string { return fmt.Sprint(p.ShotsOnTarget) }},
		{"YC", 4, false, func(p ticker.Player) string { return fmt.Sprint(p.YellowCards) }},
		{"RC", 4, false, func(p ticker.Player) string { return fmt.Sprint(p.RedCards) }},
		{"Sv", 5, true, func(p ticker.Player) string { return blankZero(p.Saves) }},
	}
	hasMinutes := slices.ContainsFunc(players, func(p ticker.Player) bool { return p.Minutes != nil })
	var cols []column
	statsWidth := 0
	for _, c := range all {
		if c.header == "Min" && !hasMinutes {
			continue
		}
		if !c.wide || width >= 78 {
			cols = append(cols, c)
			statsWidth += c.width
		}
	}
	nameWidth := min(24, max(6, width-8-statsWidth))

	header := dimStyle.Render(padLeft("#", 3) + " Pos " + padRight("Player", nameWidth))
	for _, c := range cols {
		// Style only the label, so the underline doesn't run into the padding.
		gap := strings.Repeat(" ", max(0, c.width-len(c.header)))
		if slices.Contains(playerSorts[sortBy].columns, c.header) {
			header += gap + sortedColumnStyle.Render(c.header)
		} else {
			header += dimStyle.Render(gap + c.header)
		}
	}
	lines := []string{header}
	for i, p := range sorted {
		line := padLeft(p.Jersey, 3) + "  " + padRight(p.Position, 3) + padRight(p.Name, nameWidth)
		for _, c := range cols {
			line += padLeft(c.value(p), c.width)
		}
		if i == selected {
			line = selectedStyle.Render(line)
		}
		lines = append(lines, line)
	}
	note := "St starts, Sh shots, SoT on target, Sv saves; s changes the sort."
	if hasMinutes {
		note = "St starts, Min minutes, Sh shots, SoT on target, Sv saves; s changes the sort."
	}
	lines = append(lines, dimStyle.Render(note))
	return fit(lines, width)
}

func blankZero(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func leaderLines(title string, leaders []ticker.Leader, width int) []string {
	if len(leaders) == 0 {
		return nil
	}
	lines := []string{headingStyle.Render(title)}
	for i, l := range leaders {
		matches := ""
		if l.Matches != nil {
			matches = fmt.Sprintf("in %d", *l.Matches)
		}
		player := padLeft(fmt.Sprint(i+1), 3) + "  " + padRight(l.Player, 22) + padLeft(fmt.Sprint(l.Value), 3)
		detail := "  " + padRight(matches, 6) + " " + l.Team
		if l.IsTeam {
			lines = append(lines, teamRowStyle.Render(player+detail))
		} else {
			lines = append(lines, player+dimStyle.Render(detail))
		}
	}
	return fit(lines, width)
}
