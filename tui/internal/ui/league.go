package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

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
	playedWidth       = 4 // the ranking's matches played column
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

// totalOf is a figure's season total, or its comparable number if it's a
// percentage or a ratio, which has no total to rank by.
func totalOf(s ticker.StatRow) *float64 {
	if total, err := strconv.ParseFloat(s.Value, 64); err == nil {
		return &total
	}
	return s.Number
}

// hasPerGame is whether a category can be ranked per game as well as by
// total.
func hasPerGame(d *ticker.Document, c leagueCategory) bool {
	for _, t := range d.Teams {
		if s, ok := findStat(t.SeasonStats, c.group, c.label); ok && s.PerGame != "" {
			return true
		}
	}
	return false
}

// rankingLines is every club in order for one season stat, best first, by
// total or per game.
func rankingLines(d *ticker.Document, c leagueCategory, width int, perGame bool) []string {
	type entry struct {
		id, name string
		stat     ticker.StatRow
		number   *float64 // what it's ranked by
	}
	var entries []entry
	var numbers []float64
	for id, t := range d.Teams {
		if s, ok := findStat(t.SeasonStats, c.group, c.label); ok {
			number := s.Number
			if !perGame {
				number = totalOf(s)
			}
			if number != nil {
				numbers = append(numbers, *number)
			}
			entries = append(entries, entry{id, t.Name, s, number})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		x, y := a.number, b.number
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
	nameWidth := min(26, max(3, width-statRankWidth-2-playedWidth-statValueWidth-statPerGameWidth))
	sorted, total, rate := "Ranked by percentage", dimStyle, dimStyle
	switch {
	case !hasPerGame(d, c):
	case perGame:
		sorted, rate = "Ranked per game · press s for total", sortedColumnStyle
	default:
		sorted, total = "Ranked by total · press s for per game", sortedColumnStyle
	}
	lines := []string{
		headingStyle.Render(c.label) + dimStyle.Render(" · "+order),
		dimStyle.Render(sorted),
		// Only the labels are styled, so the underline doesn't run into the padding.
		dimStyle.Render(padLeft("Rank", statRankWidth)+"  "+padRight("Team", nameWidth)+padLeft("Pl", playedWidth)+padLeft("", statValueWidth-len("Total"))) +
			total.Render("Total") + padLeft("", statPerGameWidth-len("Per game")) + rate.Render("Per game"),
	}
	behind := 0
	for _, e := range entries {
		row, ok := standingFor(d, e.id)
		covered, all := statsPlayed(d, e.id)
		if covered < all {
			behind++
		}
		played := ""
		if covered > 0 {
			played = fmt.Sprint(covered)
		}
		line := padLeft(rankAmong(numbers, e.number, e.stat.Better), statRankWidth) + "  " +
			padRight(e.name, nameWidth) + padLeft(played, playedWidth) + padLeft(e.stat.Value, statValueWidth)
		rate := perGameText(e.stat)
		if ok && row.IsTeam {
			line = teamRowStyle.Render(line + rate)
		} else {
			line += dimStyle.Render(rate)
		}
		lines = append(lines, line)
	}
	if avg, ok := findStat(d.LeagueAverages, c.group, c.label); ok {
		lines = append(lines, dimStyle.Render(padRight("", statRankWidth+2)+padRight("League average", nameWidth+playedWidth)+
			padLeft(avg.Value, statValueWidth)+perGameText(avg)))
	}
	if behind > 0 {
		clubs := fmt.Sprintf("%d clubs'", behind)
		if behind == 1 {
			clubs = "1 club's"
		}
		lines = append(lines, "")
		for _, l := range wrap("Feed hasn't added "+clubs+" latest match to these stats yet. Pl is the matches counted.", width) {
			lines = append(lines, warnStyle.Render(l))
		}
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
	return append(position, rankingLines(m.doc, c, width, m.leaguePerGame)...)
}

// toggleLeagueRanking switches the league stats tab between ranking clubs by
// total and per game.
func (m *model) toggleLeagueRanking() {
	if m.doc == nil {
		return
	}
	categories := leagueCategories(m.doc)
	if m.categoryIndex >= len(categories) {
		return
	}
	switch c := categories[m.categoryIndex]; {
	case c.leaders != nil:
		m.notice = "players are ranked by total only"
	case !hasPerGame(m.doc, c):
		m.notice = c.label + " is ranked by percentage only"
	default:
		m.leaguePerGame = !m.leaguePerGame
		m.offsets[tabLeagueStats] = 0
	}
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
