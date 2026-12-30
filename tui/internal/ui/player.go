package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// playerKey tells squad members apart. Older backends send no ids.
func playerKey(p ticker.Player) string {
	if p.ID != "" {
		return p.ID
	}
	return p.Jersey + " " + p.Name
}

// sortedPlayers is a squad in the order it's listed.
func sortedPlayers(players []ticker.Player, sortBy int) []ticker.Player {
	sorted := slices.Clone(players)
	key := playerSorts[sortBy].key
	slices.SortStableFunc(sorted, func(a, b ticker.Player) int {
		return cmp.Or(cmp.Compare(key(b), key(a)), cmp.Compare(b.Appearances, a.Appearances))
	})
	return sorted
}

func ownTeamID(d *ticker.Document) string {
	for _, r := range d.Standings {
		if r.IsTeam {
			return r.TeamID
		}
	}
	return ""
}

// squadPage is the club whose squad is on screen: on the team stats tab, or a
// club's page.
func (m model) squadPage() (teamID string, players []ticker.Player, ok bool) {
	switch {
	case m.doc == nil:
	case m.detail == nil && m.tab == tabTeamStats:
		return ownTeamID(m.doc), m.doc.Players, true
	case m.detail != nil && m.detail.isTeamPage():
		return m.detail.teamID, m.doc.Teams[m.detail.teamID].Players, true
	}
	return "", nil, false
}

// playerIndex is where the selected player is in the squad on screen, or -1.
func (m model) playerIndex() int {
	_, players, _ := m.squadPage()
	return slices.IndexFunc(sortedPlayers(players, m.playerSort), func(p ticker.Player) bool { return m.player != "" && playerKey(p) == m.player })
}

// moveInSquad handles ↑ and ↓ on a page with a squad: they scroll until a
// player is in view, and then select through the squad.
func (m *model) moveInSquad(delta int) {
	_, players, _ := m.squadPage()
	sorted := sortedPlayers(players, m.playerSort)
	offset := &m.offsets[tabTeamStats]
	var first int // the line of the first player
	if m.detail != nil {
		offset = &m.detailOffset
		_, first = teamPageLines(m.doc, m.detail.teamID, m.width, m.playerSort, -1)
	} else {
		_, first = statsLines(m.doc, m.width, m.playerSort, -1)
	}
	visible := func(i int) bool { return first+i >= *offset && first+i < *offset+m.bodyHeight() }

	at := m.playerIndex()
	next := at + delta
	if at < 0 || !visible(at) {
		m.player = ""
		next = -1
		if delta == 1 {
			for i := range sorted {
				if visible(i) {
					next = i
					break
				}
			}
		}
	}
	switch {
	case next >= 0 && next < len(sorted) && (delta == 1 || delta == -1):
		m.player = playerKey(sorted[next])
		*offset = keepVisible(*offset, first+next, m.bodyHeight())
	case next < 0:
		m.player = ""
		*offset += delta
	default:
		*offset += delta
	}
}

// openPlayer opens the selected squad member's page.
func (m *model) openPlayer() {
	teamID, players, ok := m.squadPage()
	if !ok {
		return
	}
	if !slices.ContainsFunc(players, func(p ticker.Player) bool { return playerKey(p) == m.player }) {
		m.notice = "select a player with ↓ first"
		return
	}
	m.openOver(detailView{teamID: teamID, player: m.player})
}

const (
	playerStatWidth  = 9
	playerGroupWidth = statLabelWidth + 2*playerStatWidth
)

// playerLines is a player's page. Only the configured team's players have
// more than what's in the squad list.
func playerLines(d *ticker.Document, teamID, key string, width int) []string {
	players, team := d.Teams[teamID].Players, d.Teams[teamID].Name
	if teamID == ownTeamID(d) {
		players, team = d.Players, d.Team
	}
	i := slices.IndexFunc(players, func(p ticker.Player) bool { return playerKey(p) == key })
	if i < 0 {
		return []string{dimStyle.Render("This player is no longer in the squad list.")}
	}
	p := players[i]

	position := map[string]string{"G": "Goalkeeper", "D": "Defender", "M": "Midfielder", "F": "Forward"}[p.Position]
	var facts []string
	for _, s := range []string{team, position} {
		if s != "" {
			facts = append(facts, s)
		}
	}
	league := strings.TrimSuffix(leagueOnly(d), " only")
	played := fmt.Sprintf("%d %s in the %s, %d started", p.Appearances, plural(p.Appearances, "match", "matches"), league, p.Starts)
	if p.Minutes != nil {
		played += ", " + thousands(*p.Minutes) + " minutes"
	}
	var head []string
	for _, l := range wrap(strings.Join(append(facts, played), " · "), width) {
		head = append(head, dimStyle.Render(l))
	}
	title := section(strings.TrimSpace(p.Jersey+" "+p.Name), head)

	page, ok := d.PlayerPages[p.ID]
	if !ok || teamID != ownTeamID(d) {
		row := func(label string, n int) string {
			return padRight(label, statLabelWidth) + padLeft(fmt.Sprint(n), playerStatWidth)
		}
		lines := []string{row("Goals", p.Goals), row("Assists", p.Assists), row("Shots", p.Shots),
			row("Shots on target", p.ShotsOnTarget), row("Yellow cards", p.YellowCards), row("Red cards", p.RedCards)}
		if p.Position == "G" {
			lines = append([]string{row("Saves", p.Saves)}, lines...)
		}
		var note []string
		for _, l := range wrap("Match by match and more detailed figures are only collected for "+cmp.Or(d.Team, "your team")+"'s players.", width) {
			note = append(note, dimStyle.Render(l))
		}
		return fit(joinSections(title, section("Season · "+leagueOnly(d), lines), note), width)
	}

	keeper := p.Position == "G"
	return fit(joinSections(title,
		section("Latest matches · all competitions", playerMatchLines(page.Matches, keeper)),
		section("Season by competition", playerCompetitionLines(page.Competitions, keeper)),
		section("Season · "+leagueOnly(d), playerStatLines(page.Stats, width)),
	), width)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// logColumns are the figures shown for each match or competition.
func logColumns(keeper bool) (header string, row func(ticker.PlayerTotals) string) {
	cells := func(values ...string) string {
		line := ""
		for _, v := range values {
			line += padLeft(v, 5)
		}
		return line
	}
	if keeper {
		return cells("Sv", "GC", "CS", "YC", "RC"), func(t ticker.PlayerTotals) string {
			return cells(fmt.Sprint(t.Saves), fmt.Sprint(t.GoalsConceded), blankZero(t.CleanSheets), blankZero(t.YellowCards), blankZero(t.RedCards))
		}
	}
	return cells("G", "A", "Sh", "SoT", "YC", "RC"), func(t ticker.PlayerTotals) string {
		return cells(blankZero(t.Goals), blankZero(t.Assists), fmt.Sprint(t.Shots), fmt.Sprint(t.ShotsOnTarget), blankZero(t.YellowCards), blankZero(t.RedCards))
	}
}

func playerMatchLines(matches []ticker.PlayerMatch, keeper bool) []string {
	if len(matches) == 0 {
		return nil
	}
	head, row := logColumns(keeper)
	const lead = 12 + 2 + 6 + 3 + 21 + 8
	lines := []string{dimStyle.Render(strings.Repeat(" ", lead) + head)}
	for _, m := range matches {
		role, figures := m.Role, row(m.PlayerTotals)
		if role != "Started" && role != "Sub" {
			// Whatever else ESPN says, such as an unused substitute.
			role, figures = "–", ""
		}
		day := m.KickoffUTC
		if t, ok := parseUTC(day); ok {
			day = t.Local().Format("Mon Jan 2")
		}
		outcome, score := " ", ""
		if m.Score.Team != nil && m.Score.Opponent != nil {
			outcome = resultLetter(*m.Score.Team, *m.Score.Opponent)
			score = fmt.Sprintf("%d-%d", *m.Score.Team, *m.Score.Opponent)
		}
		lines = append(lines, dimStyle.Render(padRight(day, 12))+formText(outcome)+" "+padRight(score, 6)+
			homeAwayLabel(m.HomeAway)+" "+padRight(m.Opponent, 20)+" "+padRight(role, 8)+padRight(figures, ansi.StringWidth(head))+
			"  "+dimStyle.Render(m.Competition))
	}
	return lines
}

func resultLetter(us, them int) string {
	switch {
	case us > them:
		return "W"
	case us < them:
		return "L"
	}
	return "D"
}

func playerCompetitionLines(competitions []ticker.PlayerCompetition, keeper bool) []string {
	if len(competitions) == 0 {
		return nil
	}
	head, row := logColumns(keeper)
	lines := []string{dimStyle.Render(padRight("", 36) + padLeft("St", 5) + head)}
	for _, c := range competitions {
		lines = append(lines, padRight(c.Name, 36)+padLeft(fmt.Sprint(c.Starts), 5)+row(c.PlayerTotals))
	}
	return lines
}

func playerStatLines(groups []ticker.PlayerStatGroup, width int) []string {
	if len(groups) == 0 {
		return nil
	}
	block := func(groups []ticker.PlayerStatGroup) []string {
		var sections [][]string
		for _, g := range groups {
			lines := []string{dimStyle.Render(padRight(g.Title, statLabelWidth) + padLeft("Total", playerStatWidth) + padLeft("Per 90", playerStatWidth))}
			for _, s := range g.Stats {
				lines = append(lines, padRight(s.Label, statLabelWidth)+padLeft(s.Value, playerStatWidth)+dimStyle.Render(padLeft(s.Rate, playerStatWidth)))
			}
			sections = append(sections, lines)
		}
		return joinSections(sections...)
	}
	lines := block(groups)
	if width >= 2*playerGroupWidth+3 && len(groups) > 1 {
		half := (len(groups) + 1) / 2
		lines = columns(block(groups[:half]), block(groups[half:]), playerGroupWidth)
	}
	return append(lines, "", dimStyle.Render("Per 90 minutes, or the success rate."))
}
