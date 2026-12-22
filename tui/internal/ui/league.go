package ui

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// leagueCategory is one entry on the league stats tab: a list of leading
// players, or a season stat every club is ranked by.
type leagueCategory struct {
	group, label string
	leaders      []ticker.Leader // set for the player categories
}

func leagueCategories(d *ticker.Document) []leagueCategory {
	var categories []leagueCategory
	if len(d.Leaders.Goals) > 0 {
		categories = append(categories, leagueCategory{"Players", "Top scorers", d.Leaders.Goals})
	}
	if len(d.Leaders.Assists) > 0 {
		categories = append(categories, leagueCategory{"Players", "Top assists", d.Leaders.Assists})
	}
	if len(d.Teams) < 2 {
		return categories
	}
	groups := d.LeagueAverages
	if len(groups) == 0 {
		groups = d.SeasonStats
	}
	for _, g := range groups {
		for _, s := range g.Stats {
			categories = append(categories, leagueCategory{group: g.Title, label: s.Label})
		}
	}
	return categories
}

const (
	categoryListWidth = 23
	// leagueSideBySide is the narrowest window with room for the category
	// list beside the ranking; below it only the ranking is shown.
	leagueSideBySide = 72
)

// categoryLines lists the categories under their group titles, and gives
// the line the selected one is on.
func categoryLines(categories []leagueCategory, selected int) (lines []string, at int) {
	for i, c := range categories {
		if i == 0 || categories[i-1].group != c.group {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, dimStyle.Render(c.group))
		}
		line := padRight(" "+c.label, categoryListWidth)
		if i == selected {
			at = len(lines)
			line = selectedStyle.Render(line)
		}
		lines = append(lines, line)
	}
	return lines, at
}

// rankingLines is every club in order for one season stat, best first.
func rankingLines(d *ticker.Document, c leagueCategory, width int) []string {
	type entry struct {
		id, name string
		stat     ticker.StatRow
	}
	var entries []entry
	for id, t := range d.Teams {
		if s, ok := findStat(t.SeasonStats, c.group, c.label); ok {
			entries = append(entries, entry{id, t.Name, s})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		x, y := a.stat.Number, b.stat.Number
		order := 0
		switch {
		case x == nil && y != nil:
			order = 1 // clubs without a comparable figure go last
		case x != nil && y == nil:
			order = -1
		case x != nil && y != nil && a.stat.Better == "low":
			order = cmp.Compare(*x, *y)
		case x != nil && y != nil:
			order = cmp.Compare(*y, *x)
		}
		return cmp.Or(order, cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id))
	})

	order := "highest first"
	if len(entries) > 0 && entries[0].stat.Better == "low" {
		order = "lowest first"
	}
	nameWidth := min(26, max(3, width-statRankWidth-2-statValueWidth-statPerGameWidth))
	lines := []string{
		headingStyle.Render(c.label) + dimStyle.Render(" · "+order),
		dimStyle.Render(padLeft("Rank", statRankWidth) + "  " + padRight("Team", nameWidth) +
			padLeft("Total", statValueWidth) + padLeft("Per game", statPerGameWidth)),
	}
	for _, e := range entries {
		line := padLeft(rankText(d.Teams, c.group, e.stat), statRankWidth) + "  " +
			padRight(e.name, nameWidth) + padLeft(e.stat.Value, statValueWidth)
		rate := perGameText(e.stat)
		if row, ok := standingFor(d, e.id); ok && row.IsTeam {
			line = teamRowStyle.Render(line + rate)
		} else {
			line += dimStyle.Render(rate)
		}
		lines = append(lines, line)
	}
	if avg, ok := findStat(d.LeagueAverages, c.group, c.label); ok {
		lines = append(lines, dimStyle.Render(padRight("", statRankWidth+2)+padRight("League average", nameWidth)+
			padLeft(avg.Value, statValueWidth)+perGameText(avg)))
	}
	return fit(lines, width)
}

// leaguePanel is the ranking for the selected category, unscrolled.
func (m model) leaguePanel() []string {
	categories := leagueCategories(m.doc)
	if m.categoryIndex >= len(categories) {
		return nil
	}
	width := m.width
	var position []string
	if width >= leagueSideBySide {
		width -= categoryListWidth + 3
	} else {
		position = []string{dimStyle.Render(fmt.Sprintf("Category %d of %d · ↑↓ to change", m.categoryIndex+1, len(categories)))}
	}
	c := categories[m.categoryIndex]
	if c.leaders != nil {
		return append(position, leaderLines(c.label, c.leaders, width)...)
	}
	return append(position, rankingLines(m.doc, c, width)...)
}

// leagueStatsView is the league stats tab at the current scroll position.
// The list scrolls by itself to keep the selected category in view.
func (m model) leagueStatsView() []string {
	panel := m.leaguePanel()
	if len(panel) == 0 {
		return []string{dimStyle.Render("Nothing here yet — the backend didn't send this section.")}
	}
	height := m.bodyHeight()
	panel = limit(panel[min(m.offsets[tabLeagueStats], len(panel)-1):], height)
	if m.width < leagueSideBySide {
		return panel
	}
	list, at := categoryLines(leagueCategories(m.doc), m.categoryIndex)
	start := max(0, min(at-height/2, len(list)-height))
	return columns(limit(list[start:], height), panel, categoryListWidth)
}
