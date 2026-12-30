package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

const (
	reportStatLabelWidth = 22
	reportStatWidth      = 15
	reportStatsWidth     = reportStatLabelWidth + 2*reportStatWidth
	// reportSideBySide is the narrowest window with room for the log beside
	// the statistics.
	reportSideBySide = 128
)

// reportFor is a started match's report, if the backend sent one.
func reportFor(d *ticker.Document, match ticker.LeagueMatch) (ticker.MatchReport, bool) {
	if match.State == "pre" || match.EventID == "" {
		return ticker.MatchReport{}, false
	}
	r, ok := d.MatchReports[match.EventID]
	return r, ok
}

// reportLines is a started match's page: the log of what happened and both
// clubs' statistics from the match. In progress, the log runs latest first so
// that news is at the top.
func reportLines(match ticker.LeagueMatch, r ticker.MatchReport, width int) []string {
	score := scoreText(match.HomeScore) + "-" + scoreText(match.AwayScore)
	title := match.Home + " " + score + " " + match.Away
	if r.Shootout != nil {
		title += fmt.Sprintf(" (%d-%d on penalties)", r.Shootout.Home, r.Shootout.Away)
	}

	status := r.StatusDetail
	if match.State == "in" && match.StatusDetail != "" {
		status = match.StatusDetail // from the same source as the score
	}
	details := []string{}
	for _, s := range []string{status, localKickoff(match.KickoffUTC), r.Competition, r.Venue} {
		if s != "" {
			details = append(details, s)
		}
	}
	if r.Attendance != nil {
		details = append(details, "attendance "+thousands(*r.Attendance))
	}
	if r.Referee != "" {
		details = append(details, "referee "+r.Referee)
	}
	var head []string
	for _, l := range wrap(strings.Join(details, " · "), width) {
		head = append(head, dimStyle.Render(l))
	}

	logTitle, events := "Game log", reportEventLines(r)
	if match.State == "in" {
		title += " " + errorStyle.Render("● live")
		logTitle = "Game log · latest first"
		slices.Reverse(events)
		if len(events) == 0 {
			events = []string{dimStyle.Render("Nothing to report yet.")}
		}
	}
	log := section(logTitle, events)
	stats := section("Match stats", reportStatLines(r))
	body := joinSections(log, stats)
	if width >= reportSideBySide && len(log) > 0 && len(stats) > 0 {
		left := min(width-reportStatsWidth-3, 80)
		body = columns(log, stats, left)
	}
	body = joinSections(body, section("Lineups", lineupLines(r, width)))
	return fit(append(append(section(title, head), ""), body...), width)
}

// lineupLines is both sides' lineups, beside each other if there's room, or
// nil until one is out.
func lineupLines(r ticker.MatchReport, width int) []string {
	if r.Lineups == nil {
		return nil
	}
	const sideWidth = 36
	side := func(club string, l ticker.Lineup) []string {
		title := strings.TrimSpace(club + " " + l.Formation)
		if len(l.Starters) == 0 {
			return []string{headingStyle.Render(title), dimStyle.Render("Not announced yet.")}
		}
		lines := []string{headingStyle.Render(title)}
		player := func(p ticker.LineupPlayer) string {
			return padLeft(p.Jersey, 3) + "  " + padRight(p.Name, 24) + " "
		}
		for _, p := range l.Starters {
			lines = append(lines, player(p)+dimStyle.Render(p.Position))
		}
		if len(l.Bench) > 0 {
			lines = append(lines, dimStyle.Render("Bench"))
		}
		for _, p := range l.Bench {
			lines = append(lines, dimStyle.Render(player(p)))
		}
		return lines
	}
	home, away := side(r.HomeAbbreviation, r.Lineups.Home), side(r.AwayAbbreviation, r.Lineups.Away)
	if width >= 2*sideWidth+3 {
		return columns(home, away, sideWidth)
	}
	return fit(joinSections(home, away), width)
}

// reportEventLines is one line per event: when, which club, what, and who.
// Goals carry the score after them.
func reportEventLines(r ticker.MatchReport) []string {
	var lines []string
	for _, e := range r.Events {
		score := fmt.Sprintf("%d-%d", e.HomeScore, e.AwayScore)
		if e.Kind == "half_time" {
			lines = append(lines, dimStyle.Render(strings.Repeat(" ", 15)+"Half-time "+score))
			continue
		}
		what, who := "", e.Player
		style := dimStyle
		switch e.Kind {
		case "goal", "penalty", "own_goal":
			what = map[string]string{"goal": "Goal ", "penalty": "Penalty ", "own_goal": "Own goal "}[e.Kind] + score
			style = scoreStyle
			if e.Kind != "own_goal" && e.OtherPlayer != "" {
				who += ", assist " + e.OtherPlayer
			}
		case "red_card":
			what, style = "Red card", lossStyle
		case "yellow_card":
			what, style = "Yellow card", warnStyle
		case "penalty_saved":
			what = "Penalty saved"
		case "penalty_missed":
			what = "Penalty missed"
		case "substitution":
			what = "Substitution"
			if e.OtherPlayer != "" {
				who += " for " + e.OtherPlayer
			}
		default:
			continue // from a newer backend
		}
		club := map[string]string{"home": r.HomeAbbreviation, "away": r.AwayAbbreviation}[e.Side]
		lines = append(lines, padLeft(e.Clock, 8)+"  "+padRight(club, 5)+style.Render(padRight(what, 15)+who))
	}
	return lines
}

// reportStatLines puts both clubs' figures side by side, the better in green.
func reportStatLines(r ticker.MatchReport) []string {
	if len(r.Stats) == 0 {
		return nil
	}
	row := func(label, home, away string) string {
		return padRight(label, reportStatLabelWidth) + padLeft(home, reportStatWidth) + padLeft(away, reportStatWidth)
	}
	lines := []string{dimStyle.Render(row("", r.HomeAbbreviation, r.AwayAbbreviation))}
	for _, s := range r.Stats {
		home, away := s.Home, s.Away
		switch s.Ahead {
		case "home":
			home = winStyle.Render(home)
		case "away":
			away = winStyle.Render(away)
		}
		lines = append(lines, row(s.Label, home, away))
	}
	return lines
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// playedResults is the results that have a score, the ones resultLines shows.
func playedResults(d *ticker.Document) []ticker.Match {
	return slices.DeleteFunc(slices.Clone(d.Results), func(m ticker.Match) bool {
		return m.Score == nil || m.Score.Team == nil || m.Score.Opponent == nil
	})
}

// ownMatches is every match on the fixtures tab, in the order selected
// through: upcoming, then results.
func ownMatches(d *ticker.Document) []ticker.Match {
	return append(slices.Clone(d.Fixtures), playedResults(d)...)
}

// fixturesTabLines lays out the fixtures tab with the match at index selected
// highlighted; at is the line it's on.
func fixturesTabLines(d *ticker.Document, width, selected int, muted []string) (lines []string, at int) {
	block := func(title string, rows []string, selected int) []string {
		if selected >= 0 && selected < len(rows) {
			rows[selected] = selectedStyle.Render(ansi.Strip(rows[selected]))
		}
		return section(title, rows)
	}
	results := playedResults(d)
	inResults := selected - len(d.Fixtures)
	at = selected + 1 // below the heading
	if width >= 140 {
		half := (width - 3) / 2
		if inResults >= 0 {
			at = inResults + 1
		}
		return columns(
			block("Upcoming", fixtureLines(d.Fixtures, half, muted), selected),
			block("Results", resultLines(results, half), inResults), half), at
	}
	upcoming := block("Upcoming", fixtureLines(d.Fixtures, width, muted), selected)
	if inResults >= 0 {
		at = inResults + 1
		if len(upcoming) > 0 {
			at += len(upcoming) + 1
		}
	}
	return joinSections(upcoming, block("Results", resultLines(results, width), inResults)), at
}

// asLeagueMatch is one of the team's own matches in home/away form, for the
// same pages the scores tab opens.
func asLeagueMatch(d *ticker.Document, m ticker.Match) ticker.LeagueMatch {
	ownID := ""
	for _, r := range d.Standings {
		if r.IsTeam {
			ownID = r.TeamID
		}
	}
	match := ticker.LeagueMatch{
		EventID: m.EventID, KickoffUTC: m.KickoffUTC, State: "pre", IsTeam: true,
		Home: d.Team, HomeID: ownID, Away: m.Opponent, AwayID: m.OpponentID,
	}
	if m.Score != nil {
		match.State = "post"
		match.HomeScore, match.AwayScore = m.Score.Team, m.Score.Opponent
	}
	if m.HomeAway == "away" {
		match.Home, match.Away = match.Away, match.Home
		match.HomeID, match.AwayID = match.AwayID, match.HomeID
		match.HomeScore, match.AwayScore = match.AwayScore, match.HomeScore
	}
	return match
}

// currentMatch is the team's match that's on or finished today, in any
// competition, if its report is there to open.
func currentMatch(d *ticker.Document) (ticker.LeagueMatch, bool) {
	var own ticker.Match
	state, status := "", ""
	switch {
	case d.Mode == "live" && d.Live != nil:
		own = ticker.Match{EventID: d.Live.EventID, Opponent: d.Live.Opponent, HomeAway: d.Live.HomeAway, Score: &d.Live.Score}
		state, status = "in", d.Live.StatusDetail
	case d.Mode == "matchday" && d.Matchday != nil && d.Matchday.FinalScore != nil:
		own = ticker.Match{EventID: d.Matchday.EventID, Opponent: d.Matchday.Opponent, HomeAway: d.Matchday.HomeAway, Score: d.Matchday.FinalScore}
		state = "post"
	default:
		return ticker.LeagueMatch{}, false
	}
	match := asLeagueMatch(d, own)
	match.State, match.StatusDetail = state, status
	_, ok := reportFor(d, match)
	return match, ok
}

// overviewMatch is the match enter opens from Overview: the current one, or
// the next once a lineup is out.
func overviewMatch(d *ticker.Document) (ticker.LeagueMatch, bool) {
	if match, ok := currentMatch(d); ok {
		return match, true
	}
	if len(d.Fixtures) == 0 || d.MatchReports[d.Fixtures[0].EventID].Lineups == nil {
		return ticker.LeagueMatch{}, false
	}
	return asLeagueMatch(d, d.Fixtures[0]), true
}

// latestMatch finds a match again in new data. The team's own current match
// comes first, being the most up to date.
func latestMatch(d *ticker.Document, was ticker.LeagueMatch) (ticker.LeagueMatch, bool) {
	if was.EventID == "" {
		return was, false
	}
	found, ok := was, false
	if current, on := currentMatch(d); on && current.EventID == was.EventID {
		found, ok = current, true
	} else if i := slices.IndexFunc(d.LeagueMatches, func(x ticker.LeagueMatch) bool { return x.EventID == was.EventID }); i >= 0 {
		found, ok = d.LeagueMatches[i], true
	} else {
		own := ownMatches(d)
		if i := slices.IndexFunc(own, func(x ticker.Match) bool { return x.EventID == was.EventID }); i >= 0 {
			found, ok = asLeagueMatch(d, own[i]), true
		}
	}
	if found.KickoffUTC == "" {
		found.KickoffUTC = was.KickoffUTC
	}
	return found, ok
}

// openOwnMatch opens the selected match from the fixtures tab: a finished
// one's report, or an upcoming one's comparison if both clubs have stats.
func (m *model) openOwnMatch() {
	own := ownMatches(m.doc)
	if m.fixtureIndex >= len(own) {
		return
	}
	match := asLeagueMatch(m.doc, own[m.fixtureIndex])
	if match.State == "post" {
		if _, ok := reportFor(m.doc, match); !ok {
			m.notice = "no report for this match"
			return
		}
	} else if _, ok := m.doc.Teams[own[m.fixtureIndex].OpponentID]; !ok && m.doc.MatchReports[match.EventID].Lineups == nil &&
		len(m.doc.HeadToHead[match.EventID]) == 0 {
		m.notice = "no league stats for " + own[m.fixtureIndex].Opponent
		return
	}
	m.detail = &detailView{match: &match}
	m.detailOffset = 0
}

// keepOwnMatch keeps the same match selected on the fixtures tab in new data,
// including when it has moved from upcoming to results.
func (m *model) keepOwnMatch(doc *ticker.Document) {
	old := ownMatches(m.doc)
	if m.fixtureIndex >= len(old) {
		return
	}
	was := old[m.fixtureIndex]
	if i := slices.IndexFunc(ownMatches(doc), func(x ticker.Match) bool {
		if was.EventID != "" {
			return x.EventID == was.EventID
		}
		return x.Opponent == was.Opponent && x.KickoffUTC == was.KickoffUTC
	}); i >= 0 {
		m.fixtureIndex = i
	}
}
