package ui

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// playerSort is a column the squad table can be ordered by.
type playerSort struct {
	name string
	key  func(ticker.Player) int
}

var playerSorts = []playerSort{
	{"apps", func(p ticker.Player) int { return p.Appearances }},
	{"goals", func(p ticker.Player) int { return p.Goals }},
	{"assists", func(p ticker.Player) int { return p.Assists }},
	{"shots", func(p ticker.Player) int { return p.Shots }},
	{"cards", func(p ticker.Player) int { return p.YellowCards + 2*p.RedCards }},
}

// statsLines is the stats tab: season numbers, the squad, and league leaders.
func statsLines(d *ticker.Document, width, sortBy int) []string {
	title := "Season"
	if d.Team != "" {
		title = d.Team + " season"
	}
	var season []string
	if width >= 110 && len(d.SeasonStats) > 1 {
		half := (len(d.SeasonStats) + 1) / 2
		colWidth := (width - 3) / 2
		season = columns(statGroupLines(d.SeasonStats[:half], colWidth),
			statGroupLines(d.SeasonStats[half:], colWidth), colWidth)
	} else {
		season = statGroupLines(d.SeasonStats, width)
	}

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
		section("Squad · sorted by "+playerSorts[sortBy].name, squadLines(d.Players, width, sortBy)),
		leaders,
	)
}

func statGroupLines(groups []ticker.StatGroup, width int) []string {
	var sections [][]string
	for _, g := range groups {
		lines := []string{dimStyle.Render(padRight(g.Title, 24) + padLeft("Total", 9) + padLeft("Per game", 10))}
		for _, s := range g.Stats {
			lines = append(lines, padRight(s.Label, 24)+padLeft(s.Value, 9)+dimStyle.Render(padLeft(s.PerGame, 10)))
		}
		sections = append(sections, lines)
	}
	return fit(joinSections(sections...), width)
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

	wide := width >= 72
	columns := func(apps, starts, g, a, sh, sot, yc, rc, sv string) string {
		line := padLeft(apps, 5) + padLeft(starts, 4) + padLeft(g, 4) + padLeft(a, 4)
		if wide {
			line += padLeft(sh, 5) + padLeft(sot, 5)
		}
		line += padLeft(yc, 4) + padLeft(rc, 4)
		if wide {
			line += padLeft(sv, 5)
		}
		return line
	}
	header := columns("Apps", "St", "G", "A", "Sh", "SoT", "YC", "RC", "Sv")
	nameWidth := min(24, max(6, width-8-len(header)))

	lines := []string{dimStyle.Render(padLeft("#", 3) + " Pos " + padRight("Player", nameWidth) + header)}
	for _, p := range sorted {
		lines = append(lines, padLeft(p.Jersey, 3)+"  "+padRight(p.Position, 3)+padRight(p.Name, nameWidth)+
			columns(fmt.Sprint(p.Appearances), fmt.Sprint(p.Starts), fmt.Sprint(p.Goals), fmt.Sprint(p.Assists),
				fmt.Sprint(p.Shots), fmt.Sprint(p.ShotsOnTarget), fmt.Sprint(p.YellowCards), fmt.Sprint(p.RedCards),
				blankZero(p.Saves)))
	}
	lines = append(lines, dimStyle.Render("Premier League only. St starts, Sh shots, SoT on target, Sv saves; s changes the sort."))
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
