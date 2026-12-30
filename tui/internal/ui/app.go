package ui

import (
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// refreshEvery matches the backend's fastest poll interval (live mode).
const refreshEvery = time.Minute

// refreshLive is used while a match is on, so an update shows up within
// seconds of the backend having it, or of the chosen delay.
const refreshLive = 10 * time.Second

// clock is the time everything is shown as of; a replay has its own.
var clock = time.Now

// Replay plays a recording instead of showing what's on now.
type Replay struct {
	Clock func() time.Time // the time in the recording
	Every time.Duration    // how often to fetch
}

const (
	tabOverview = iota
	tabTable
	tabNews
	tabFixtures
	tabScores
	tabTeamStats
	tabLeagueStats
	tabCount
)

var tabNames = [tabCount]string{"Overview", "Table", "News", "Fixtures", "Scores", "Team Stats", "League Stats"}

// chromeHeight is the lines around the body: banner, tab bar, a blank line
// above the body, and the footer.
const chromeHeight = 4

// newsDetailHeight is reserved under the news list for the selected story.
const newsDetailHeight = 7

type (
	docMsg struct {
		doc *ticker.Document
		err error
	}
	tickMsg   time.Time
	openedMsg struct{ err error }
)

type model struct {
	version string // shown in the footer

	alertsOff  bool
	saveAlerts func(on bool) error
	notify     func(alert)
	delay      time.Duration // how far behind to keep everything shown
	saveDelay  func(time.Duration) error
	muted      []string // event ids of matches without alerts, oldest choice first
	saveMuted  func(ids []string) error
	// lastMatch is kept through documents without a match, so one failed
	// poll in the backend neither hides a goal nor repeats an alert.
	lastMatch ownMatch
	// lineupSeen is the match whose lineup was last seen announced.
	lineupSeen string
	held       []heldDoc // data the delay is holding back, oldest first

	fetch func() (*ticker.Document, error)
	every time.Duration // how often to fetch, if not refreshInterval's choice
	open  func(url string) error

	doc      *ticker.Document
	err      error  // from the latest fetch; doc keeps the last good copy
	notice   string // shown in the footer until the next key press
	fetching bool

	width, height int
	tab           int
	offsets       [tabCount]int
	newsIndex     int
	teamNewsOnly  bool
	playerSort    int    // index into playerSorts
	player        string // selected squad member, see playerKey; "" for none
	tableIndex    int    // selected row on the table tab
	scoresIndex   int    // selected match on the scores tab
	fixtureIndex  int    // selected match on the fixtures tab, see ownMatches
	categoryIndex int    // selected category on the league stats tab
	leaguePerGame bool   // whether that tab ranks clubs per game, not by total

	detail       *detailView // open page over the current tab, if any
	detailOffset int
	panel        *panel // the alerts and delay panel, over everything, if open
	help         bool   // whether the help page is over the current tab
	helpOffset   int
}

// Run starts the interactive UI and blocks until the user quits. version is
// shown in the bottom right corner. replay is nil except to play a recording.
func Run(version string, fetch func() (*ticker.Document, error), alerts AlertSettings, replay *Replay) error {
	m := model{version: version, alertsOff: !alerts.On, saveAlerts: alerts.SaveOn, muted: alerts.Muted, saveMuted: alerts.SaveMuted,
		delay: alerts.Delay, saveDelay: alerts.SaveDelay,
		notify: notifyDesktop, fetch: fetch, open: openInBrowser, fetching: true}
	if replay != nil {
		clock, m.every = replay.Clock, replay.Every
	}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.fetchCmd(), m.tick())
}

func (m model) fetchCmd() tea.Cmd {
	return func() tea.Msg {
		doc, err := m.fetch()
		return docMsg{doc, err}
	}
}

func (m model) tick() tea.Cmd {
	return tea.Tick(m.refreshInterval(), func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) refreshInterval() time.Duration {
	if m.every > 0 {
		return m.every
	}
	doc := m.doc
	if len(m.held) > 0 {
		doc = m.held[len(m.held)-1].doc
	}
	if doc != nil && (doc.Mode == "live" ||
		slices.ContainsFunc(doc.LeagueMatches, func(x ticker.LeagueMatch) bool { return x.State == "in" })) {
		return refreshLive
	}
	return refreshEvery
}

func openInBrowser(url string) error {
	// The URL comes from a feed; never hand the opener anything but a web link.
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return fmt.Errorf("no link for this story")
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, url).Run()
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		if m.fetching {
			return m, m.tick()
		}
		m.fetching = true
		return m, tea.Batch(m.fetchCmd(), m.tick())
	case docMsg:
		m.fetching = false
		m.err = msg.err
		if msg.err == nil {
			cmd := m.hold(msg.doc, clock())
			return m.clamped(), cmd
		}
	case releaseMsg:
		cmd := m.release(clock())
		return m.clamped(), cmd
	case openedMsg:
		if msg.err != nil {
			m.notice = "couldn't open browser: " + msg.err.Error()
		}
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m.clamped(), nil
}

// show puts new data on screen and sends the alerts it brings.
func (m *model) show(doc *ticker.Document) tea.Cmd {
	match := ownMatchIn(doc)
	news := alertsMsg{matchID: match.id}
	lineup, seen := lineupAlert(doc, m.lineupSeen)
	m.lineupSeen = seen
	if m.doc != nil { // on starting up, nothing is news yet
		news.alerts = matchAlerts(m.lastMatch, match, doc.Team)
	} else {
		lineup.alerts = nil
	}
	if match.state != "" {
		m.lastMatch = match
	}
	*m = m.withDoc(doc)
	return tea.Batch(m.showAlerts(lineup), m.showAlerts(news))
}

// withDoc swaps in fresh data, keeping the same story selected even if newer
// ones have arrived above it.
func (m model) withDoc(doc *ticker.Document) model {
	var selected ticker.NewsItem
	if news := m.news(); m.newsIndex < len(news) {
		selected = news[m.newsIndex]
	}
	if m.doc == nil {
		now := clock()
		m.offsets[tabScores] = todayOffset(doc.LeagueMatches, now)
		m.scoresIndex = firstFromToday(doc.LeagueMatches, now)
		m.tableIndex = max(0, slices.IndexFunc(doc.Table(), func(r ticker.TableRow) bool { return r.IsTeam }))
	} else {
		// Keep the same team and match selected as rows move or the
		// scores window slides on.
		if old := m.doc.Table(); m.tableIndex < len(old) {
			id := old[m.tableIndex].TeamID
			if i := slices.IndexFunc(doc.Table(), func(r ticker.TableRow) bool { return r.TeamID == id }); id != "" && i >= 0 {
				m.tableIndex = i
			}
		}
		m.keepOwnMatch(doc)
		if m.scoresIndex < len(m.doc.LeagueMatches) {
			old := m.doc.LeagueMatches[m.scoresIndex]
			if i := slices.IndexFunc(doc.LeagueMatches, func(x ticker.LeagueMatch) bool {
				return x.Home == old.Home && x.Away == old.Away && x.KickoffUTC == old.KickoffUTC
			}); i >= 0 {
				m.scoresIndex = i
			}
		}
	}
	if m.detail != nil && m.detail.match != nil {
		// The open match's score and state move on too.
		if match, ok := latestMatch(doc, *m.detail.match); ok {
			m.detail = &detailView{match: &match}
		}
	}
	m.doc = doc
	m.selectStory(selected)
	return m
}

// firstFromToday is the index of the first match today or later, or the
// last match when they're all in the past.
func firstFromToday(matches []ticker.LeagueMatch, now time.Time) int {
	year, month, day := now.Local().Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, time.Local)
	for i, match := range matches {
		if t, ok := parseUTC(match.KickoffUTC); ok && !t.Before(midnight) {
			return i
		}
	}
	return max(0, len(matches)-1)
}

// todayOffset is the scroll position in the scores tab that puts today's box
// at the top, with older scores above it.
func todayOffset(matches []ticker.LeagueMatch, now time.Time) int {
	_, line, _ := leagueLines(matches, pageWidth, now, -1)
	return line
}

func (m *model) selectStory(story ticker.NewsItem) {
	for i, item := range m.news() {
		if item.Title == story.Title && item.URL == story.URL {
			m.newsIndex = i
			return
		}
	}
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.notice = ""
	if m.panel != nil {
		return m.handlePanelKey(msg.String())
	}
	if m.help && m.handleHelpKey(msg) {
		return m, nil
	}
	page := max(1, m.bodyHeight()-1)
	switch key := msg.String(); key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "1", "2", "3", "4", "5", "6", "7":
		m.tab, m.detail = int(key[0]-'1'), nil
	case "tab", "right", "l":
		m.tab, m.detail = (m.tab+1)%tabCount, nil
	case "shift+tab", "left", "h":
		m.tab, m.detail = (m.tab+tabCount-1)%tabCount, nil
	case "esc", "backspace":
		m.closeDetail()
	case "c":
		m.openTrends()
	case "down", "j":
		m.move(1)
	case "up", "k":
		m.move(-1)
	case "pgdown", " ", "ctrl+d":
		m.movePage(page)
	case "pgup", "ctrl+u":
		m.movePage(-page)
	case "home", "g":
		m.move(-1 << 20)
	case "end", "G":
		m.move(1 << 20)
	case "t":
		if m.tab == tabNews {
			var selected ticker.NewsItem
			if news := m.news(); m.newsIndex < len(news) {
				selected = news[m.newsIndex]
			}
			m.teamNewsOnly = !m.teamNewsOnly
			m.newsIndex = 0
			m.selectStory(selected)
		}
	case "?":
		m.help, m.helpOffset = true, 0
	case "a":
		m.panel = &panel{row: panelAlerts}
	case "d":
		m.panel = &panel{row: panelDelay}
	case "+", "=":
		cmd := m.setDelay(m.delay + time.Second)
		return m.clamped(), cmd
	case "-":
		cmd := m.setDelay(m.delay - time.Second)
		return m.clamped(), cmd
	case "m":
		m.toggleMute(m.muteTarget())
	case "s":
		if _, _, ok := m.squadPage(); ok {
			m.playerSort = (m.playerSort + 1) % len(playerSorts)
		} else if m.detail == nil && m.tab == tabLeagueStats {
			m.toggleLeagueRanking()
		}
	case "enter", "o":
		if news := m.news(); m.tab == tabNews && m.newsIndex < len(news) {
			url, open := news[m.newsIndex].URL, m.open
			return m, func() tea.Msg { return openedMsg{open(url)} }
		}
		m.openDetail()
	case "r":
		if !m.fetching {
			m.fetching = true
			return m, m.fetchCmd()
		}
	}
	return m.clamped(), nil
}

// openDetail opens the selected club's page from the table, or the selected
// match's report or comparison from the scores or fixtures.
func (m *model) openDetail() {
	if _, _, ok := m.squadPage(); ok {
		m.openPlayer()
		return
	}
	if m.doc == nil || m.detail != nil {
		return
	}
	switch {
	case m.tab == tabTable && m.tableIndex < len(m.doc.Table()):
		row := m.doc.Table()[m.tableIndex]
		if _, ok := m.doc.Teams[row.TeamID]; !ok {
			m.notice = "no stats for " + row.Team + " yet"
			return
		}
		m.detail = &detailView{teamID: row.TeamID}
	case m.tab == tabScores && m.scoresIndex < len(m.doc.LeagueMatches):
		match := m.doc.LeagueMatches[m.scoresIndex]
		m.detail = &detailView{match: &match}
	case m.tab == tabFixtures:
		m.openOwnMatch()
		return
	case m.tab == tabOverview:
		match, ok := overviewMatch(m.doc)
		if !ok {
			return
		}
		m.detail = &detailView{match: &match}
	default:
		return
	}
	m.detailOffset = 0
}

func (m *model) move(delta int) {
	if _, _, ok := m.squadPage(); ok && (delta == 1 || delta == -1) {
		m.moveInSquad(delta)
		return
	}
	switch {
	case m.detail != nil:
		m.detailOffset += delta
	case m.tab == tabNews:
		m.newsIndex += delta
	case m.tab == tabTable:
		m.tableIndex += delta
	case m.tab == tabScores:
		m.scoresIndex += delta
	case m.tab == tabFixtures:
		m.fixtureIndex += delta
	case m.tab == tabLeagueStats:
		m.categoryIndex += delta
		m.offsets[tabLeagueStats] = 0
	default:
		m.offsets[m.tab] += delta
	}
}

// movePage moves by a page, which on the league stats tab scrolls the
// ranking rather than changing category.
func (m *model) movePage(delta int) {
	if m.detail == nil && m.tab == tabLeagueStats {
		m.offsets[tabLeagueStats] += delta
		return
	}
	m.move(delta)
}

// keepVisible scrolls offset just enough for line to be in view.
func keepVisible(offset, line, height int) int {
	return max(min(offset, line), line-height+1)
}

// clamped pulls the selection and scroll offsets back into range after
// anything that may have changed them, the data, or the window size.
func (m model) clamped() model {
	if m.doc == nil || m.width == 0 {
		return m
	}
	m.newsIndex = max(0, min(m.newsIndex, len(m.news())-1))
	if m.tab == tabNews {
		// Scroll only as far as needed to keep the selection visible.
		rows := m.newsRows()
		offset := min(m.offsets[tabNews], m.newsIndex)
		offset = max(offset, m.newsIndex-rows+1)
		m.offsets[tabNews] = max(0, min(offset, len(m.news())-rows))
		return m
	}
	if m.detail != nil {
		last := len(m.detailLines()) - m.bodyHeight()
		m.detailOffset = max(0, min(m.detailOffset, last))
		return m
	}
	if m.tab == tabLeagueStats {
		m.categoryIndex = max(0, min(m.categoryIndex, len(leagueCategories(m.doc))-1))
		last := len(m.leaguePanel()) - m.bodyHeight()
		m.offsets[tabLeagueStats] = max(0, min(m.offsets[tabLeagueStats], last))
		return m
	}
	now := clock()
	switch m.tab {
	case tabTable:
		m.tableIndex = max(0, min(m.tableIndex, len(m.doc.Table())-1))
		// The league heading and the column headings come first.
		m.offsets[tabTable] = keepVisible(m.offsets[tabTable], m.tableIndex+2, m.bodyHeight())
	case tabScores:
		m.scoresIndex = max(0, min(m.scoresIndex, len(m.doc.LeagueMatches)-1))
		if _, _, at := leagueLines(m.doc.LeagueMatches, m.width, now, -1); m.scoresIndex < len(at) {
			m.offsets[tabScores] = keepVisible(m.offsets[tabScores], at[m.scoresIndex], m.bodyHeight())
		}
	case tabFixtures:
		m.fixtureIndex = max(0, min(m.fixtureIndex, len(ownMatches(m.doc))-1))
		_, at := fixturesTabLines(m.doc, m.width, m.fixtureIndex, m.muted)
		m.offsets[tabFixtures] = keepVisible(m.offsets[tabFixtures], at, m.bodyHeight())
		if at == 1 {
			m.offsets[tabFixtures] = 0 // the heading too
		}
	}
	last := len(m.tabLines(now)) - m.bodyHeight()
	m.offsets[m.tab] = max(0, min(m.offsets[m.tab], last))
	return m
}

func (m model) bodyHeight() int { return max(1, m.height-chromeHeight) }

func (m model) newsRows() int {
	if m.bodyHeight() < 2*newsDetailHeight {
		return m.bodyHeight()
	}
	return m.bodyHeight() - newsDetailHeight
}

func (m model) news() []ticker.NewsItem {
	if m.doc == nil {
		return nil
	}
	if !m.teamNewsOnly {
		return m.doc.News
	}
	var team []ticker.NewsItem
	for _, item := range m.doc.News {
		if item.IsTeam {
			team = append(team, item)
		}
	}
	return team
}

func (m model) View() string {
	if m.width == 0 {
		return ""
	}

	header := bannerStyle.Foreground(idleColor).Render("TEAM TICKER")
	var body []string
	if m.doc != nil {
		header = banner(m.doc)
	}
	switch {
	case m.help && m.panel == nil:
		m.scrollHelp(0) // the window may have changed size
		body = m.helpLines()[m.helpOffset:]
	case m.doc != nil:
		if m.panel != nil {
			body = m.panelLines()
		} else if m.detail != nil {
			body = m.detailLines()
			body = body[min(m.detailOffset, len(body)):]
		} else if m.tab == tabNews {
			body = m.newsView(clock())
		} else if m.tab == tabLeagueStats {
			body = m.leagueStatsView()
		} else {
			body = m.tabLines(clock())
			body = body[min(m.offsets[m.tab], len(body)):]
		}
	case m.panel != nil:
		body = m.panelLines()
	case len(m.held) > 0:
		body = wrap("A match is on. Its score will show once it's "+delayText(m.delay)+" old, the delay you set; press a to change it.", m.width)
	case m.err != nil:
		body = append(wrap(m.err.Error(), m.width), "", dimStyle.Render("Retrying every minute; press r to retry now."))
	default:
		body = []string{dimStyle.Render("Loading…")}
	}

	body = limit(body, m.bodyHeight())
	for len(body) < m.bodyHeight() {
		body = append(body, "")
	}

	lines := append([]string{m.headerLine(header), m.tabBar(), ""}, body...)
	lines = append(lines, m.footerLine())
	return strings.Join(fit(lines, m.width), "\n")
}

func (m model) tabBar() string {
	tabs := make([]string, tabCount)
	render := func(padding int) {
		for i, name := range tabNames {
			style := tabStyle
			if i == m.tab {
				style = activeTabStyle
			}
			tabs[i] = style.Padding(0, padding).Render(fmt.Sprintf("%d %s", i+1, name))
		}
	}
	render(1)
	if bar := strings.Join(tabs, ""); ansi.StringWidth(bar) <= m.width {
		return bar
	}
	// Closer together, all the tabs fit in 80 columns.
	render(0)
	return strings.Join(tabs, " ")
}

func (m model) footerLine() string {
	mute := m.muteHint()
	keys := "tab switch · ↑↓ scroll · a alerts and delay · " + mute + "r refresh · q quit"
	if m.doc != nil && m.tab == tabOverview {
		if _, ok := overviewMatch(m.doc); ok {
			keys = "enter match · " + keys
		}
	}
	switch {
	case m.detail != nil && m.detail.isTeamPage():
		keys = "esc back · ↑↓ select · enter player · c charts · s sort squad · q quit"
	case m.detail != nil && m.detail.teamID != "":
		keys = "esc back · ↑↓ scroll · q quit"
	case m.detail != nil:
		keys = "esc back · ↑↓ scroll · " + mute + "q quit"
	case m.tab == tabTeamStats:
		keys = "↑↓ select · enter player · c charts · s sort squad · r refresh · q quit"
	case m.tab == tabLeagueStats:
		keys = "↑↓ category · s total/per game · PgUp/PgDn scroll · r refresh · q quit"
	case m.tab == tabTable:
		keys = "↑↓ select · enter team stats · r refresh · q quit"
	case m.tab == tabScores || m.tab == tabFixtures:
		keys = "↑↓ select · enter match details · " + mute + "r refresh · q quit"
	}
	if m.tab == tabNews {
		keys = "↑↓ select · enter open · t team only · r refresh · q quit"
		if m.teamNewsOnly {
			keys = "↑↓ select · enter open · t all news · r refresh · q quit"
		}
	}

	if m.help {
		keys = "esc close · ↑↓ scroll · q quit"
	}
	if m.panel != nil {
		keys = "↑↓ select · ←→ delay · enter change · esc close"
	}

	var status string
	switch {
	case m.notice != "":
		status = warnStyle.Render(m.notice)
	case m.fetching:
		status = dimStyle.Render("refreshing…")
	case m.err != nil && m.doc != nil:
		status = errorStyle.Render("refresh failed") + " " + footer(m.doc.GeneratedAt)
	case m.doc != nil:
		status = footer(m.doc.GeneratedAt)
	}
	line := status + "  " + dimStyle.Render(keys)
	if m.version == "" {
		return line
	}
	// Bottom right, unless the window is too narrow for it.
	version := "v" + m.version
	gap := m.width - ansi.StringWidth(line) - ansi.StringWidth(version)
	if gap < 2 {
		return line
	}
	return line + strings.Repeat(" ", gap) + dimStyle.Render(version)
}

// tabLines is the full, unscrolled content of every tab but news and league
// stats, which lay themselves out.
func (m model) tabLines(now time.Time) []string {
	d, w := m.doc, m.width
	var lines []string
	switch m.tab {
	case tabOverview:
		lines = m.overview(now)
	case tabTable:
		lines = section(tableTitle(d, d.League), tableLines(d.Table(), w, m.tableIndex))
	case tabFixtures:
		lines, _ = fixturesTabLines(d, w, m.fixtureIndex, m.muted)
	case tabScores:
		lines, _, _ = leagueLines(d.LeagueMatches, w, now, m.scoresIndex)
	case tabTeamStats:
		lines, _ = statsLines(d, w, m.playerSort, m.playerIndex())
	}
	if len(lines) == 0 {
		return []string{dimStyle.Render("Nothing here yet — the backend didn't send this section.")}
	}
	return lines
}

// detailLines is the full, unscrolled content of the open detail page.
func (m model) detailLines() []string {
	switch {
	case m.detail.player != "":
		return playerLines(m.doc, m.detail.teamID, m.detail.player, m.width)
	case m.detail.trends:
		return trendLines(m.doc, m.detail.teamID, m.width)
	case m.detail.teamID != "":
		lines, _ := teamPageLines(m.doc, m.detail.teamID, m.width, m.playerSort, m.playerIndex())
		return lines
	}
	if r, ok := reportFor(m.doc, *m.detail.match); ok {
		return reportLines(*m.detail.match, r, m.width)
	}
	return compareLines(m.doc, *m.detail.match, m.width)
}

func (m model) overview(now time.Time) []string {
	d := m.doc
	side := func(w int) []string {
		return joinSections(
			section("Coming up", fixtureLines(limit(d.Fixtures, 4), w, m.muted)),
			section("Recent results", resultLines(limit(d.Results, 4), w)),
			section("Latest news", headlineLines(limit(teamFirst(d.News), 10), w, now)),
		)
	}
	top := fit(hero(d, now, m.width), m.width)
	if m.width < 110 {
		return joinSections(top, side(m.width), section(tableTitle(d, "Table"), tableLines(d.Table(), m.width, -1)))
	}
	// 50 columns fits the compact table (with form); the rest goes to news.
	const left = 50
	return joinSections(top, columns(section(tableTitle(d, "Table"), tableLines(d.Table(), left, -1)), side(m.width-left-3), left))
}

// columns places two blocks side by side, three spaces apart.
func columns(left, right []string, leftWidth int) []string {
	lines := make([]string, max(len(left), len(right)))
	for i := range lines {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lines[i] = padRight(l, leftWidth) + "   " + r
	}
	return lines
}

func (m model) newsView(now time.Time) []string {
	news := m.news()
	if len(news) == 0 {
		return []string{dimStyle.Render("No news to show.")}
	}

	rows := m.newsRows()
	start := min(m.offsets[tabNews], len(news)-1)
	var lines []string
	for i, item := range limit(news[start:], rows) {
		line := padRight(headlineLine(item, now), m.width)
		switch {
		case start+i == m.newsIndex:
			line = selectedStyle.Render(line)
		case item.IsTeam:
			line = teamRowStyle.Render(line)
		}
		lines = append(lines, line)
	}
	if rows == m.bodyHeight() {
		return lines // too short a window for the detail pane
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}

	item := news[m.newsIndex]
	textWidth := min(m.width, 100)
	detail := []string{dimStyle.Render(strings.Repeat("─", m.width))}
	detail = append(detail, limit(wrap(headingStyle.Render(item.Title), textWidth), 2)...)
	summary := wrap(item.Summary, textWidth)
	if room := newsDetailHeight - len(detail) - 1; len(summary) > room {
		summary = summary[:room]
		summary[room-1] = ansi.Truncate(summary[room-1], textWidth-1, "") + "…"
	}
	detail = append(detail, summary...)
	return append(append(lines, detail...), dimStyle.Render(item.URL))
}
