package ui

import (
	"cmp"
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

// statsLines is the stats tab: season numbers, the squad, and league leaders.
func statsLines(d *ticker.Document, width, sortBy int) []string {
	only := leagueOnly(d)
	title := "Season · " + only
	if d.Team != "" {
		title = d.Team + " season · " + only
	}
	season := seasonBlock(d.SeasonStats, d.LeagueAverages, width)

	var leaders []string
	scorers := leaderLines("Top scorers", d.Leaders.Goals, width)
	assists := leaderLines("Top assists", d.Leaders.Assists, width)
	if width >= 100 && len(scorers) > 0 && len(assists) > 0 {
		colWidth := (width - 3) / 2
		leaders = columns(leaderLines("Top scorers", d.Leaders.Goals, colWidth),
			leaderLines("Top assists", d.Leaders.Assists, colWidth), colWidth)
	} else {
		leaders = joinSections(scorers, assists)
	}

	return joinSections(
		section(title, season),
		section("Squad · "+only+" · sorted by "+playerSorts[sortBy].name, squadLines(d.Players, width, sortBy)),
		leaders,
	)
}

// leagueOnly qualifies season stats: ESPN's team and player season stats
// cover the league only, not cups or Europe.
func leagueOnly(d *ticker.Document) string {
	if d.League != "" {
		return d.League + " only"
	}
	return "league only"
}

// seasonBlock lays out season stat groups, in two columns when there's room.
func seasonBlock(groups, averages []ticker.StatGroup, width int) []string {
	need := 110
	if len(averages) > 0 {
		need = 2*statGroupWidth + 3
	}
	if width >= need && len(groups) > 1 {
		half := (len(groups) + 1) / 2
		colWidth := (width - 3) / 2
		return columns(statGroupLines(groups[:half], averages, colWidth),
			statGroupLines(groups[half:], averages, colWidth), colWidth)
	}
	return statGroupLines(groups, averages, width)
}

// statGroupWidth is a stat group's width with the league average column.
const statGroupWidth = 24 + 9 + 10 + 11

// statGroupLines shows each figure with its per-game rate and, when given,
// the league average; a figure better than average is green, worse is red.
func statGroupLines(groups, averages []ticker.StatGroup, width int) []string {
	var sections [][]string
	for _, g := range groups {
		head := padRight(g.Title, 24) + padLeft("Total", 9) + padLeft("Per game", 10)
		if len(averages) > 0 {
			head += padLeft("League avg", 11)
		}
		lines := []string{dimStyle.Render(head)}
		for _, s := range g.Stats {
			value := padLeft(s.Value, 9)
			avg, ok := findStat(averages, g.Title, s.Label)
			if ok && shown(s) != shown(avg) {
				switch better(s, avg) {
				case 1:
					value = winStyle.Render(value)
				case -1:
					value = lossStyle.Render(value)
				}
			}
			line := padRight(s.Label, 24) + value + dimStyle.Render(padLeft(s.PerGame, 10))
			if len(averages) > 0 {
				line += dimStyle.Render(padLeft(averageText(avg, ok), 11))
			}
			lines = append(lines, line)
		}
		sections = append(sections, lines)
	}
	return fit(joinSections(sections...), width)
}

// averageText is a league average in comparable form, or "" when missing.
func averageText(avg ticker.StatRow, ok bool) string {
	if !ok {
		return ""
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

func squadLines(players []ticker.Player, width, sortBy int) []string {
	if len(players) == 0 {
		return nil
	}
	sorted := slices.Clone(players)
	key := playerSorts[sortBy].key
	slices.SortStableFunc(sorted, func(a, b ticker.Player) int {
		return cmp.Or(cmp.Compare(key(b), key(a)), cmp.Compare(b.Appearances, a.Appearances))
	})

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
	for _, p := range sorted {
		line := padLeft(p.Jersey, 3) + "  " + padRight(p.Position, 3) + padRight(p.Name, nameWidth)
		for _, c := range cols {
			line += padLeft(c.value(p), c.width)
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
