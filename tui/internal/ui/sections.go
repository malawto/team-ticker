package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// Every function here returns finished lines no wider than the width it was
// given, so callers can stack, scroll, or place them side by side freely.

const kickoffLayout = "Mon Jan 2  3:04 PM"

// padRight truncates or pads s to exactly width terminal cells.
func padRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func padLeft(s string, width int) string {
	return strings.Repeat(" ", max(0, width-ansi.StringWidth(s))) + s
}

func fit(lines []string, width int) []string {
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return lines
}

func wrap(s string, width int) []string {
	return strings.Split(ansi.Wrap(s, max(1, width), ""), "\n")
}

func localKickoff(utc string) string {
	if t, ok := parseUTC(utc); ok {
		return t.Local().Format(kickoffLayout)
	}
	return utc
}

func homeAwayLabel(homeAway string) string {
	switch homeAway {
	case "home":
		return "vs"
	case "away":
		return "at"
	default:
		return "vs/at"
	}
}

func scoreText(score *int) string {
	if score == nil {
		return "–"
	}
	return fmt.Sprint(*score)
}

func countdown(until time.Duration) string {
	switch {
	case until <= 0:
		return "kicking off"
	case until < time.Hour:
		return fmt.Sprintf("in %dm", int(until.Minutes()))
	case until < 24*time.Hour:
		return fmt.Sprintf("in %dh%dm", int(until.Hours()), int(until.Minutes())%60)
	default:
		return fmt.Sprintf("in %dd%dh", int(until.Hours())/24, int(until.Hours())%24)
	}
}

// hero is the mode-specific block at the top: the live or final score with
// its scorers and statistics, or when the next match is.
func hero(doc *ticker.Document, now time.Time, width int) []string {
	switch {
	case doc.Mode == "live" && doc.Live != nil:
		l := doc.Live
		detail := make([]string, 0, 2)
		for _, s := range []string{l.Clock, l.StatusDetail} {
			if s != "" && (len(detail) == 0 || detail[0] != s) {
				detail = append(detail, s)
			}
		}
		lines := []string{
			homeAwayLabel(l.HomeAway) + " " + headingStyle.Render(l.Opponent),
			scoreStyle.Render(scoreText(l.Score.Team)+" — "+scoreText(l.Score.Opponent)) +
				"  " + dimStyle.Render(strings.Join(detail, ", ")),
		}
		return append(append(lines, eventLines(l.Events)...), ownStatLines(doc, l.EventID, l.HomeAway, l.Stats, width)...)

	case doc.Mode == "matchday" && doc.Matchday != nil:
		m := doc.Matchday
		lines := []string{homeAwayLabel(m.HomeAway) + " " + headingStyle.Render(m.Opponent)}
		if m.FinalScore != nil {
			lines = append(lines, scoreStyle.Render(
				"Final: "+scoreText(m.FinalScore.Team)+" — "+scoreText(m.FinalScore.Opponent)))
			return append(append(lines, eventLines(m.Events)...), ownStatLines(doc, m.EventID, m.HomeAway, m.Stats, width)...)
		}
		return append(lines, dimStyle.Render("Kick-off: "+kickoffWithCountdown(m.KickoffUTC, now)))

	case doc.Mode == "idle":
		if len(doc.Fixtures) == 0 {
			return []string{headingStyle.Render("Next fixture"), dimStyle.Render("None scheduled")}
		}
		next := doc.Fixtures[0]
		where := kickoffWithCountdown(next.KickoffUTC, now)
		for _, s := range []string{next.Competition, next.Venue} {
			if s != "" {
				where += " · " + s
			}
		}
		return []string{
			headingStyle.Render("Next: ") + homeAwayLabel(next.HomeAway) + " " + headingStyle.Render(next.Opponent),
			dimStyle.Render(where),
		}
	}
	return []string{errorStyle.Render(fmt.Sprintf("unrecognized mode %q in ticker.json", doc.Mode))}
}

func kickoffWithCountdown(utc string, now time.Time) string {
	t, ok := parseUTC(utc)
	if !ok {
		return utc
	}
	return localKickoff(utc) + " (" + countdown(t.Sub(now)) + ")"
}

func eventLines(events []ticker.MatchEvent) []string {
	var lines []string
	for _, e := range events {
		text := e.Player
		switch e.Kind {
		case "own_goal":
			text += " (OG)"
		case "penalty":
			text += " (pen)"
		case "red_card":
			text += " (red card)"
		}
		line := padLeft(e.Clock, 7) + "  " + text
		if e.Side == "team" {
			line = teamRowStyle.Render(line)
		} else {
			line = dimStyle.Render(line)
		}
		lines = append(lines, line)
	}
	return lines
}

// ownStatLines is the statistics of the team's current match, its own figures
// first: every one in its report, in two columns if there's room, or without a
// report the few that come with the score.
func ownStatLines(doc *ticker.Document, eventID, homeAway string, few []ticker.MatchStat, width int) []string {
	r, ok := doc.MatchReports[eventID]
	if !ok || eventID == "" || len(r.Stats) == 0 {
		return matchStatLines(few)
	}
	if homeAway == "away" {
		r.HomeAbbreviation, r.AwayAbbreviation = r.AwayAbbreviation, r.HomeAbbreviation
		r.Stats = slices.Clone(r.Stats)
		for i, s := range r.Stats {
			s.Home, s.Away = s.Away, s.Home
			s.Ahead = map[string]string{"home": "away", "away": "home"}[s.Ahead]
			r.Stats[i] = s
		}
	}
	if width < 2*reportStatsWidth+3 {
		return append([]string{""}, reportStatLines(r)...)
	}
	left, right := r, r
	half := (len(r.Stats) + 1) / 2
	left.Stats, right.Stats = r.Stats[:half], r.Stats[half:]
	return append([]string{""}, columns(reportStatLines(left), reportStatLines(right), reportStatsWidth)...)
}

// matchStatLines lays out both teams' match statistics around a centred
// label, bolding whichever side is ahead, e.g. "  57%    Possession    43%".
func matchStatLines(stats []ticker.MatchStat) []string {
	if len(stats) == 0 {
		return nil
	}
	lines := []string{""}
	for _, s := range stats {
		team, opponent := s.Team, s.Opponent
		if a, b, ok := comparable(team, opponent); ok && a != b && s.Label != "Fouls" &&
			!strings.HasSuffix(s.Label, "cards") && s.Label != "Offsides" {
			if a > b {
				team = scoreStyle.Render(team)
			} else {
				opponent = scoreStyle.Render(opponent)
			}
		}
		label := s.Label
		pad := max(0, 15-ansi.StringWidth(label))
		label = strings.Repeat(" ", pad/2) + label + strings.Repeat(" ", pad-pad/2)
		lines = append(lines, padLeft(team, 5)+"  "+dimStyle.Render(label)+"  "+opponent)
	}
	return lines
}

// comparable parses two formatted statistics ("57%", "12") as numbers.
func comparable(a, b string) (float64, float64, bool) {
	var x, y float64
	_, errA := fmt.Sscanf(strings.TrimSuffix(a, "%"), "%g", &x)
	_, errB := fmt.Sscanf(strings.TrimSuffix(b, "%"), "%g", &y)
	return x, y, errA == nil && errB == nil
}

func zoneStyle(zone string) lipgloss.Style {
	z := strings.ToLower(zone)
	switch {
	case strings.Contains(z, "relegation"):
		return lipgloss.NewStyle().Foreground(liveColor)
	case strings.Contains(z, "champions league"):
		return lipgloss.NewStyle().Foreground(idleColor)
	case strings.Contains(z, "europa"):
		return lipgloss.NewStyle().Foreground(matchdayColor)
	default:
		return lipgloss.NewStyle().Foreground(winColor)
	}
}

func zoneMark(zone string) string {
	if zone == "" {
		return " "
	}
	return zoneStyle(zone).Render("▌")
}

func goalDifference(gd int) string {
	if gd == 0 {
		return "0"
	}
	return fmt.Sprintf("%+d", gd)
}

func formText(form string) string {
	var b strings.Builder
	for _, r := range form {
		switch r {
		case 'W':
			b.WriteString(winStyle.Render("W"))
		case 'L':
			b.WriteString(lossStyle.Render("L"))
		default:
			b.WriteString(dimStyle.Render(string(r)))
		}
	}
	return b.String()
}

// tableTitle adds to a table's heading when it includes matches in progress.
func tableTitle(d *ticker.Document, title string) string {
	if len(d.LiveTable) == 0 {
		return title
	}
	if title == "" {
		return "As it stands"
	}
	return title + " · as it stands"
}

// tableLines is the league table, dropping the W/D/L/goals columns and then
// form as width shrinks. While matches are on, a dot marks the teams playing
// and arrows the places gained and lost. The row at index selected (-1 for
// none) is highlighted, and is always on line selected+1.
func tableLines(rows []ticker.TableRow, width, selected int) []string {
	if len(rows) == 0 {
		return nil
	}
	// An older backend sends no form or W/D/L; showing zeros would be wrong.
	detailed, hasForm, moving := false, false, false
	for _, r := range rows {
		detailed = detailed || r.Wins+r.Draws+r.Losses > 0
		hasForm = hasForm || r.Form != ""
		moving = moving || r.Playing || r.Change != 0
	}
	detailed = detailed && width >= 72
	hasForm = hasForm && width >= 46

	numbers := func(played, w, d, l, gf, ga, gd, pts string) string {
		line := padLeft(played, 4)
		if detailed {
			line += padLeft(w, 4) + padLeft(d, 4) + padLeft(l, 4) + padLeft(gf, 5) + padLeft(ga, 5)
		}
		return line + padLeft(gd, 5) + padLeft(pts, 5)
	}

	header := numbers("Pl", "W", "D", "L", "GF", "GA", "GD", "Pts")
	lead := 5
	if moving {
		lead += 5
	}
	fixed := lead + ansi.StringWidth(header)
	if hasForm {
		fixed += 7
	}
	nameWidth := min(26, max(3, width-fixed))

	head := strings.Repeat(" ", lead) + padRight("Team", nameWidth) + header
	if hasForm {
		head += "  Form"
	}
	lines := []string{dimStyle.Render(head)}

	var zones []string
	for i, r := range rows {
		position := padLeft(fmt.Sprint(r.Position), 3) + " "
		move := ""
		if moving {
			move = moveText(r, i != selected)
		}
		line := padRight(r.Team, nameWidth) +
			numbers(fmt.Sprint(r.Played), fmt.Sprint(r.Wins), fmt.Sprint(r.Draws), fmt.Sprint(r.Losses),
				fmt.Sprint(r.GoalsFor), fmt.Sprint(r.GoalsAgainst),
				goalDifference(r.GoalDifference), fmt.Sprint(r.Points))
		switch {
		case i == selected:
			if hasForm {
				line += "  " + padRight(r.Form, 5)
			}
			line = selectedStyle.Render(position + move + line)
		case r.IsTeam:
			line = teamRowStyle.Render(position) + move + teamRowStyle.Render(line)
		default:
			line = position + move + line
		}
		line = zoneMark(r.Zone) + line
		if hasForm && i != selected {
			line += "  " + formText(r.Form)
		}
		lines = append(lines, line)
		if r.Zone != "" && (len(zones) == 0 || zones[len(zones)-1] != r.Zone) {
			zones = append(zones, r.Zone)
		}
	}
	if len(zones) > 0 {
		legend := make([]string, len(zones))
		for i, zone := range zones {
			legend[i] = zoneMark(zone) + dimStyle.Render(zone)
		}
		lines = append(lines, strings.Join(legend, "  "))
	}
	return fit(lines, width)
}

// moveText is five cells: a dot if the team is playing, then the places gained
// or lost as things stand.
func moveText(r ticker.TableRow, coloured bool) string {
	dot, move, style := " ", "", dimStyle
	if r.Playing {
		dot = "●"
	}
	switch {
	case r.Change > 0:
		move, style = fmt.Sprintf("▲%d", r.Change), winStyle
	case r.Change < 0:
		move, style = fmt.Sprintf("▼%d", -r.Change), lossStyle
	}
	if move = padRight(move, 4); !coloured {
		return dot + move
	}
	return errorStyle.Render(dot) + style.Render(move)
}

// fixtureLines is one line per upcoming match, marking those with muted alerts.
func fixtureLines(matches []ticker.Match, width int, muted []string) []string {
	var lines []string
	for _, m := range matches {
		note := m.Competition
		if slices.Contains(muted, m.EventID) {
			note += " · muted"
		}
		lines = append(lines, dimStyle.Render(padRight(localKickoff(m.KickoffUTC), 21))+
			homeAwayLabel(m.HomeAway)+" "+padRight(m.Opponent, 24)+" "+dimStyle.Render(note))
	}
	return fit(lines, width)
}

func resultLines(matches []ticker.Match, width int) []string {
	var lines []string
	for _, m := range matches {
		if m.Score == nil || m.Score.Team == nil || m.Score.Opponent == nil {
			continue
		}
		us, them := *m.Score.Team, *m.Score.Opponent
		outcome := "D"
		if us > them {
			outcome = "W"
		} else if us < them {
			outcome = "L"
		}
		day := m.KickoffUTC
		if t, ok := parseUTC(day); ok {
			day = t.Local().Format("Mon Jan 2")
		}
		lines = append(lines, dimStyle.Render(padRight(day, 12))+
			formText(outcome)+" "+padRight(fmt.Sprintf("%d-%d", us, them), 6)+
			homeAwayLabel(m.HomeAway)+" "+padRight(m.Opponent, 24)+" "+dimStyle.Render(m.Competition))
	}
	return fit(lines, width)
}

// leagueLines groups the league's matches under a heading per local day.
// Today's matches sit in a box, an empty one when there are none, so the
// day is easy to find; todayLine is the box's first line. The match at index
// selected (-1 for none) is highlighted, and matchLine[i] is where match i is.
func leagueLines(matches []ticker.LeagueMatch, width int, now time.Time, selected int) (lines []string, todayLine int, matchLine []int) {
	const statusWidth = 16
	nameWidth := min(24, max(6, (width-29)/2))
	inner := max(1, min(width-4, 2*nameWidth+9+statusWidth))

	type day struct {
		date    time.Time // local midnight
		lines   []string
		matches []int // index into matches of each line; -1 for none
	}
	midnight := func(t time.Time) time.Time {
		y, m, d := t.Local().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	}
	today := midnight(now)

	var days []day
	matchLine = make([]int, len(matches))
	for i, m := range matches {
		t, ok := parseUTC(m.KickoffUTC)
		if !ok {
			continue
		}
		if date := midnight(t); len(days) == 0 || !days[len(days)-1].date.Equal(date) {
			days = append(days, day{date: date})
		}

		middle, status := "v", t.Local().Format("3:04 PM")
		if m.State != "pre" {
			middle, status = scoreText(m.HomeScore)+"-"+scoreText(m.AwayScore), m.StatusDetail
		}
		home := ansi.Truncate(m.Home, nameWidth, "…")
		line := padLeft(home, nameWidth) + "  " + padRight(padLeft(middle, 3), 5) + " " +
			padRight(m.Away, nameWidth)
		switch {
		case i == selected:
			line = selectedStyle.Render(line + " " + padRight(status, statusWidth))
		case m.IsTeam:
			line = teamRowStyle.Render(line)
		}
		if i != selected {
			if m.State == "in" {
				status = errorStyle.Render("● " + status)
			} else {
				status = dimStyle.Render(status)
			}
			line += " " + status
		}
		last := &days[len(days)-1]
		last.lines = append(last.lines, line)
		last.matches = append(last.matches, i)
	}
	if len(days) == 0 {
		return nil, 0, matchLine
	}

	at := slices.IndexFunc(days, func(d day) bool { return !d.date.Before(today) })
	if at < 0 {
		at = len(days)
	}
	if at == len(days) || !days[at].date.Equal(today) {
		days = slices.Insert(days, at, day{date: today, lines: []string{dimStyle.Render("No league matches today")}, matches: []int{-1}})
	}

	for i, d := range days {
		if i > 0 {
			lines = append(lines, "")
		}
		name := d.date.Format("Monday, January 2")
		if !d.date.Equal(today) {
			lines = append(lines, headingStyle.Render(name))
			for j, line := range d.lines {
				if d.matches[j] >= 0 {
					matchLine[d.matches[j]] = len(lines)
				}
				lines = append(lines, "  "+line)
			}
			continue
		}
		todayLine = len(lines)
		label := ansi.Truncate("Today · "+name, max(0, inner-2), "…")
		dashes := strings.Repeat("─", max(1, inner-1-ansi.StringWidth(label)))
		lines = append(lines, todayBorderStyle.Render("╭─ ")+todayLabelStyle.Render(label)+todayBorderStyle.Render(" "+dashes+"╮"))
		side := todayBorderStyle.Render("│")
		for j, line := range d.lines {
			if d.matches[j] >= 0 {
				matchLine[d.matches[j]] = len(lines)
			}
			lines = append(lines, side+" "+padRight(line, inner)+" "+side)
		}
		lines = append(lines, todayBorderStyle.Render("╰"+strings.Repeat("─", inner+2)+"╯"))
	}
	return fit(lines, width), todayLine, matchLine
}

func newsAge(published string, now time.Time) string {
	t, ok := parseUTC(published)
	if !ok {
		return ""
	}
	age := now.Sub(t)
	switch {
	case age < time.Hour:
		return fmt.Sprintf("%dm", max(0, int(age.Minutes())))
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh", int(age.Hours()))
	default:
		return fmt.Sprintf("%dd", int(age.Hours())/24)
	}
}

// headlineLine is one unstyled row of the news list; ★ marks team news.
func headlineLine(item ticker.NewsItem, now time.Time) string {
	star := " "
	if item.IsTeam {
		star = "★"
	}
	return padLeft(newsAge(item.Published, now), 4) + " " + padRight(item.Source, 4) + " " + star + " " + item.Title
}

func headlineLines(items []ticker.NewsItem, width int, now time.Time) []string {
	var lines []string
	for _, item := range items {
		lines = append(lines, headlineLine(item, now))
	}
	return fit(lines, width)
}
