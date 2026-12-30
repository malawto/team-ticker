package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

const (
	chartHeight    = 12
	chartAxisWidth = 5
	// chartColumn is the most cells a match takes up.
	chartColumn = 3
)

// openTrends opens the charts of the club whose stats are on screen.
func (m *model) openTrends() {
	teamID, _, ok := m.squadPage()
	if !ok {
		return
	}
	if len(m.doc.Trends[teamID].Points) == 0 {
		m.notice = "no charts for this club yet"
		return
	}
	m.openOver(detailView{teamID: teamID, trends: true})
}

// line is one plotted series: a value after each match.
type line struct {
	name   string
	mark   string
	style  lipgloss.Style
	values []float64
}

// plot draws lines over a grid of height rows, the first covering top and the
// last bottom, with axis naming a row. Where lines meet, the first is on top.
func plot(lines []line, matches, width, height int, top, bottom float64, axis func(row int) string) []string {
	step := max(1, min(chartColumn, (width-chartAxisWidth)/max(1, matches)))
	// Too narrow for every match: keep the latest.
	from := max(0, matches-max(1, (width-chartAxisWidth)/step))

	rows := make([][]string, height)
	for i := range rows {
		rows[i] = slices.Repeat([]string{" "}, (matches-from)*step)
	}
	for _, l := range slices.Backward(lines) {
		for i := from; i < len(l.values) && i < matches; i++ {
			row := 0
			if top != bottom {
				row = int(math.Round((l.values[i] - top) / (bottom - top) * float64(height-1)))
			}
			rows[max(0, min(row, height-1))][(i-from)*step+step-1] = l.style.Render(l.mark)
		}
	}
	var out []string
	for i, row := range rows {
		out = append(out, padLeft(axis(i), chartAxisWidth-1)+dimStyle.Render("│")+strings.Join(row, ""))
	}
	out = append(out, dimStyle.Render(strings.Repeat(" ", chartAxisWidth-1)+"└"+strings.Repeat("─", (matches-from)*step)))

	// Number every fifth match, and the first.
	numbers := []rune(strings.Repeat(" ", chartAxisWidth+(matches-from)*step))
	for i := from; i < matches; i++ {
		if n := i + 1; n%5 == 0 || n == 1 {
			text := []rune(fmt.Sprint(n))
			copy(numbers[chartAxisWidth+(i-from)*step+step-len(text):], text)
		}
	}
	out = append(out, dimStyle.Render(strings.TrimRight(string(numbers), " ")))

	if len(lines) > 1 {
		var legend []string
		for _, l := range lines {
			legend = append(legend, l.style.Render(l.mark)+" "+l.name)
		}
		out = append(out, strings.Repeat(" ", chartAxisWidth)+strings.Join(legend, "   "))
	}
	return fit(out, width)
}

// totalsPlot plots running totals from zero up.
func totalsPlot(lines []line, matches, width int) []string {
	top := 1.0
	for _, l := range lines {
		for _, v := range l.values {
			top = max(top, v)
		}
	}
	top = math.Ceil(top)
	return plot(lines, matches, width, chartHeight, top, 0, func(row int) string {
		if row%3 != 0 && row != chartHeight-1 || row == chartHeight-3 {
			return ""
		}
		return fmt.Sprintf("%.0f", top*(1-float64(row)/float64(chartHeight-1)))
	})
}

func floats(values []int) []float64 {
	out := make([]float64, len(values))
	for i, v := range values {
		out[i] = float64(v)
	}
	return out
}

// running is the running total of a figure per match, as far as it's known.
func running(values []*float64) []float64 {
	var out []float64
	sum := 0.0
	for _, v := range values {
		if v == nil {
			break
		}
		sum += *v
		out = append(out, sum)
	}
	return out
}

func last[T any](values []T) T { return values[len(values)-1] }

// trendLines is a club's season in charts, match by match: its position and
// points, and its goals against expected goals where they're known.
func trendLines(d *ticker.Document, teamID string, width int) []string {
	t := d.Trends[teamID]
	matches := len(t.Points)
	if matches == 0 || len(t.Positions) != matches || len(t.GoalsFor) != matches || len(t.GoalsAgainst) != matches {
		return []string{dimStyle.Render("No charts for this club yet.")}
	}
	name := d.Teams[teamID].Name
	if row, ok := standingFor(d, teamID); ok {
		name = row.Team
	}

	own := func(values []float64, label string) line { return line{label, "●", winStyle, values} }
	other := func(values []float64, label string) line { return line{label, "○", warnStyle, values} }

	// A row for every place in the table, with its zone.
	clubs := max(len(d.Standings), slices.Max(t.Positions))
	position := func(width int) []string {
		text := fmt.Sprintf("Position · %s now, best %s, worst %s", ordinal(last(t.Positions)),
			ordinal(slices.Min(t.Positions)), ordinal(slices.Max(t.Positions)))
		if row, ok := standingFor(d, teamID); ok {
			text = strings.Replace(text, ordinal(last(t.Positions))+" now", ordinal(row.Position)+" now", 1)
		}
		return section(text, plot([]line{own(floats(t.Positions), "")}, matches, width, clubs, 1, float64(clubs), func(row int) string {
			zone := ""
			if row < len(d.Standings) {
				zone = d.Standings[row].Zone
			}
			return fmt.Sprint(row+1) + zoneMark(zone)
		}))
	}

	// Points are set against the leaders', or for the leaders, second place's.
	points := func(width int) []string {
		lines := []line{own(floats(t.Points), name)}
		for _, r := range d.Standings {
			if rival := d.Trends[r.TeamID].Points; r.TeamID != teamID && len(rival) > 0 {
				lines = append(lines, other(floats(limit(rival, matches)), r.Team+" ("+ordinal(r.Position)+")"))
				break
			}
		}
		return section(fmt.Sprintf("Points · %d from %d", last(t.Points), matches), totalsPlot(lines, matches, width))
	}

	goals := func(title string, scored []int, expected []*float64) func(int) []string {
		return func(width int) []string {
			lines := []line{own(floats(scored), title)}
			text := fmt.Sprintf("%s · %d", title, last(scored))
			if xg := running(expected); len(xg) > 0 {
				lines = append(lines, other(xg, "expected"))
				text += fmt.Sprintf(", %.1f expected", last(xg))
				if len(xg) < matches {
					text += fmt.Sprintf(" from the first %d", len(xg))
				}
			}
			return section(text, totalsPlot(lines, matches, width))
		}
	}
	attack, defence := goals("Goals", t.GoalsFor, t.ExpectedGoals), goals("Goals conceded", t.GoalsAgainst, t.ExpectedAgainst)

	title := []string{headingStyle.Render(name + " · match by match"), dimStyle.Render(strings.TrimSuffix(leagueOnly(d), " only") + " matches only, worked out from results")}
	const minChart = 58
	if width < 2*minChart+3 {
		return fit(joinSections(title, position(width), points(width), attack(width), defence(width)), width)
	}
	half := (width - 3) / 2
	left, right := joinSections(position(half)), joinSections(points(half))
	// The position chart is the taller: keep the rows of charts level.
	return fit(joinSections(title, columns(left, right, half), columns(attack(half), defence(half), half)), width)
}

// previewLines is how the two clubs of an upcoming match come into it: their
// latest results and last meetings.
func previewLines(d *ticker.Document, match ticker.LeagueMatch, width int) []string {
	form := func(teamID string, width int) []string {
		page := d.Teams[teamID]
		return section(page.Name+" · last "+fmt.Sprint(len(page.Results)), resultLines(page.Results, width))
	}
	const minForm = 50
	var results []string
	if half := (width - 3) / 2; half >= minForm {
		results = columns(form(match.HomeID, half), form(match.AwayID, half), half)
	} else {
		results = joinSections(form(match.HomeID, width), form(match.AwayID, width))
	}
	return joinSections(results, section("Last meetings", meetingLines(d.HeadToHead[match.EventID], width)))
}

func meetingLines(meetings []ticker.Meeting, width int) []string {
	nameWidth := 0
	for _, m := range meetings {
		nameWidth = max(nameWidth, ansi.StringWidth(m.Home), ansi.StringWidth(m.Away))
	}
	nameWidth = min(nameWidth, max(6, (width-20)/2))
	var lines []string
	for _, m := range meetings {
		day := m.KickoffUTC
		if t, ok := parseUTC(day); ok {
			day = t.Local().Format("Jan 2, 2006")
		}
		home, away := padLeft(ansi.Truncate(m.Home, nameWidth, "…"), nameWidth), padRight(m.Away, nameWidth)
		switch {
		case m.HomeScore > m.AwayScore:
			home = scoreStyle.Render(home)
		case m.HomeScore < m.AwayScore:
			away = scoreStyle.Render(away)
		}
		lines = append(lines, dimStyle.Render(padRight(day, 14))+home+fmt.Sprintf(" %d-%d ", m.HomeScore, m.AwayScore)+
			away+"  "+dimStyle.Render(m.Competition))
	}
	return fit(lines, width)
}
