// Package ticker decodes and fetches the team-ticker backend's ticker.json
// document — see the top-level README's "ticker.json schema" section for
// the authoritative shape. Field names/types here must track that schema.
package ticker

// Document is the full ticker.json payload. Exactly one of Live, Matchday,
// or Idle is populated, selected by Mode; everything below them is present in
// every mode.
type Document struct {
	Mode     string    `json:"mode"`
	Live     *Live     `json:"live,omitempty"`
	Matchday *Matchday `json:"matchday,omitempty"`
	Idle     *Idle     `json:"idle,omitempty"`

	Team      string     `json:"team"`
	League    string     `json:"league"`
	Standings []TableRow `json:"standings"`
	// LiveTable is Standings with the scores of matches in progress added;
	// empty when there's nothing to add. See Table.
	LiveTable     []TableRow    `json:"live_table"`
	Fixtures      []Match       `json:"fixtures"`
	Results       []Match       `json:"results"`
	LeagueMatches []LeagueMatch `json:"league_matches"`
	// Started matches by event id: LeagueMatches, Results and Live; and those
	// about to start whose lineups are out.
	MatchReports map[string]MatchReport `json:"match_reports"`
	News         []NewsItem             `json:"news"`
	SeasonStats  []StatGroup            `json:"season_stats"`
	Players      []Player               `json:"players"`
	Leaders      Leaders                `json:"leaders"`
	// Every league club by team id, and the league's average season stats.
	Teams          map[string]TeamPage `json:"teams"`
	LeagueAverages []StatGroup         `json:"league_averages"`
	// More on the configured team's players, by player id.
	PlayerPages map[string]PlayerPage `json:"player_pages"`
	// How each club's season has gone, by team id.
	Trends map[string]Trend `json:"trends"`
	// The clubs' last few meetings, newest first, by upcoming match's event id.
	HeadToHead map[string][]Meeting `json:"head_to_head"`

	GeneratedAt string `json:"generated_at"`
}

// Table is the league table as it stands: with matches in progress added, if
// there are any.
func (d *Document) Table() []TableRow {
	if len(d.LiveTable) > 0 {
		return d.LiveTable
	}
	return d.Standings
}

// Match is one of the team's own fixtures or results. Score is only set for
// results.
type Match struct {
	EventID              string `json:"event_id"`
	OpponentID           string `json:"opponent_id"`
	Opponent             string `json:"opponent"`
	OpponentAbbreviation string `json:"opponent_abbreviation"`
	HomeAway             string `json:"home_away"`
	KickoffUTC           string `json:"kickoff_utc"`
	Competition          string `json:"competition"`
	Venue                string `json:"venue"`
	Score                *Score `json:"score,omitempty"`
}

// LeagueMatch is any match in the team's league. State is "pre", "in" or
// "post"; scores are nil before kickoff.
type LeagueMatch struct {
	EventID      string `json:"event_id"`
	Home         string `json:"home"`
	Away         string `json:"away"`
	HomeID       string `json:"home_id"`
	AwayID       string `json:"away_id"`
	HomeScore    *int   `json:"home_score"`
	AwayScore    *int   `json:"away_score"`
	KickoffUTC   string `json:"kickoff_utc"`
	State        string `json:"state"`
	StatusDetail string `json:"status_detail"`
	IsTeam       bool   `json:"is_team"`
}

// MatchReport is a match's log and statistics, so far if it's in progress. Shootout and
// Attendance are nil when there was none or it isn't known.
type MatchReport struct {
	Competition      string        `json:"competition"`
	StatusDetail     string        `json:"status_detail"`
	HomeAbbreviation string        `json:"home_abbreviation"`
	AwayAbbreviation string        `json:"away_abbreviation"`
	Shootout         *Shootout     `json:"shootout"`
	Venue            string        `json:"venue"`
	Attendance       *int          `json:"attendance"`
	Referee          string        `json:"referee"`
	Lineups          *Lineups      `json:"lineups"` // nil until announced
	Events           []ReportEvent `json:"events"`
	Stats            []ReportStat  `json:"stats"`
}

type Lineups struct {
	Home Lineup `json:"home"`
	Away Lineup `json:"away"`
}

// Lineup is one side's players for a match. Starters is empty if only the
// other side's is out.
type Lineup struct {
	Formation string         `json:"formation"`
	Starters  []LineupPlayer `json:"starters"`
	Bench     []LineupPlayer `json:"bench"`
}

// LineupPlayer has ESPN's position code, e.g. "CD-L"; "" on the bench.
type LineupPlayer struct {
	Name     string `json:"name"`
	Jersey   string `json:"jersey"`
	Position string `json:"position"`
}

type Shootout struct {
	Home int `json:"home"`
	Away int `json:"away"`
}

// ReportEvent is one entry in a match's log. Side ("home", "away" or "") is
// who a goal counts for, so an own goal's scorer plays for the other side.
// OtherPlayer assisted the goal or was substituted off. The score is the one
// after the event.
type ReportEvent struct {
	Kind        string `json:"kind"`
	Clock       string `json:"clock"`
	Side        string `json:"side"`
	Player      string `json:"player"`
	OtherPlayer string `json:"other_player"`
	HomeScore   int    `json:"home_score"`
	AwayScore   int    `json:"away_score"`
}

// ReportStat is one statistic, already formatted. Ahead is the side with the
// better figure, or "" when level or neither is clearly better.
type ReportStat struct {
	Label string `json:"label"`
	Home  string `json:"home"`
	Away  string `json:"away"`
	Ahead string `json:"ahead"`
}

type NewsItem struct {
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	URL       string `json:"url"`
	Source    string `json:"source"`
	Published string `json:"published"`
	IsTeam    bool   `json:"is_team"`
}

// MatchStat is one row of a match's statistics, already formatted, e.g.
// {"Possession", "57%", "43%"}.
type MatchStat struct {
	Label    string `json:"label"`
	Team     string `json:"team"`
	Opponent string `json:"opponent"`
}

// StatGroup is a titled block of the team's season statistics. PerGame is
// empty where an average makes no sense (percentages, ratios).
type StatGroup struct {
	Title string    `json:"title"`
	Stats []StatRow `json:"stats"`
}

// StatRow is one season figure. Number is comparable between teams (a
// per-game figure or a percentage); Better is "high", "low" or "" when
// neither is clearly better. Older backends send neither.
type StatRow struct {
	Label   string   `json:"label"`
	Value   string   `json:"value"`
	PerGame string   `json:"per_game"`
	Number  *float64 `json:"number"`
	Better  string   `json:"better"`
}

// TeamPage is one club's season stats, league squad and matches. Only the
// configured team's squad has minutes.
type TeamPage struct {
	Name         string      `json:"name"`
	Abbreviation string      `json:"abbreviation"`
	SeasonStats  []StatGroup `json:"season_stats"`
	// StatsPlayed is how many matches SeasonStats covers, which can be fewer
	// than the table has; 0 if unknown.
	StatsPlayed int      `json:"stats_played"`
	Players     []Player `json:"players"`
	// The last five, newest first, and next five in all competitions. Older
	// backends send neither.
	Results  []Match `json:"results"`
	Fixtures []Match `json:"fixtures"`
}

// Player is one squad member's league statistics this season. Position is
// G, D, M or F.
type Player struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Jersey        string `json:"jersey"`
	Position      string `json:"position"`
	Appearances   int    `json:"appearances"`
	Starts        int    `json:"starts"`
	Minutes       *int   `json:"minutes"` // nil when unknown
	Goals         int    `json:"goals"`
	Assists       int    `json:"assists"`
	Shots         int    `json:"shots"`
	ShotsOnTarget int    `json:"shots_on_target"`
	YellowCards   int    `json:"yellow_cards"`
	RedCards      int    `json:"red_cards"`
	Saves         int    `json:"saves"`
}

// PlayerPage is a player's league season in detail, their season in each
// competition, including for their country, and their latest matches, newest
// first.
type PlayerPage struct {
	Stats        []PlayerStatGroup   `json:"stats"`
	Competitions []PlayerCompetition `json:"competitions"`
	Matches      []PlayerMatch       `json:"matches"`
}

type PlayerStatGroup struct {
	Title string       `json:"title"`
	Stats []PlayerStat `json:"stats"`
}

// PlayerStat has its rate per 90 minutes, or for a completed/attempted figure
// the success rate; "" if unknown.
type PlayerStat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Rate  string `json:"rate"`
}

type PlayerTotals struct {
	Goals         int `json:"goals"`
	Assists       int `json:"assists"`
	Shots         int `json:"shots"`
	ShotsOnTarget int `json:"shots_on_target"`
	YellowCards   int `json:"yellow_cards"`
	RedCards      int `json:"red_cards"`
	CleanSheets   int `json:"clean_sheets"`
	Saves         int `json:"saves"`
	GoalsConceded int `json:"goals_conceded"`
}

type PlayerCompetition struct {
	Name   string `json:"name"`
	Starts int    `json:"starts"`
	PlayerTotals
}

// PlayerMatch is one match of a player's. Role is "Started" or "Sub" if they
// played.
type PlayerMatch struct {
	EventID     string `json:"event_id"`
	KickoffUTC  string `json:"kickoff_utc"`
	Competition string `json:"competition"`
	Opponent    string `json:"opponent"`
	HomeAway    string `json:"home_away"`
	Score       Score  `json:"score"`
	Role        string `json:"role"`
	PlayerTotals
}

// Trend has an entry per league match the club has finished, oldest first:
// its position that night and its totals. The expected goals are per match,
// nil if unknown, and only sent for the configured team.
type Trend struct {
	Positions       []int      `json:"positions"`
	Points          []int      `json:"points"`
	GoalsFor        []int      `json:"goals_for"`
	GoalsAgainst    []int      `json:"goals_against"`
	ExpectedGoals   []*float64 `json:"expected_goals"`
	ExpectedAgainst []*float64 `json:"expected_against"`
}

// Meeting is a past match between two clubs.
type Meeting struct {
	KickoffUTC  string `json:"kickoff_utc"`
	Competition string `json:"competition"`
	Home        string `json:"home"`
	Away        string `json:"away"`
	HomeScore   int    `json:"home_score"`
	AwayScore   int    `json:"away_score"`
}

type Leaders struct {
	Goals   []Leader `json:"goals"`
	Assists []Leader `json:"assists"`
}

type Leader struct {
	Player  string `json:"player"`
	Team    string `json:"team"`
	Value   int    `json:"value"`
	Matches *int   `json:"matches"`
	IsTeam  bool   `json:"is_team"`
}

// MatchEvent is a goal or red card. Side ("team" or "opponent") is who a goal
// counts for, so an own goal's scorer plays for the other side.
type MatchEvent struct {
	Kind   string `json:"kind"`
	Clock  string `json:"clock"`
	Player string `json:"player"`
	Side   string `json:"side"`
}

type Score struct {
	Team     *int `json:"team"`
	Opponent *int `json:"opponent"`
}

type Live struct {
	EventID      string `json:"event_id"` // "" before kickoff
	Opponent     string `json:"opponent"`
	HomeAway     string `json:"home_away"`
	Score        Score  `json:"score"`
	Clock        string `json:"clock"`
	Period       *int   `json:"period"`
	StatusDetail string `json:"status_detail"`

	Events []MatchEvent `json:"events"`
	Stats  []MatchStat  `json:"stats"`
}

type Matchday struct {
	EventID    string `json:"event_id"` // "" before kickoff
	Opponent   string `json:"opponent"`
	HomeAway   string `json:"home_away"`
	KickoffUTC string `json:"kickoff_utc,omitempty"`
	FinalScore *Score `json:"final_score,omitempty"`

	Events []MatchEvent `json:"events"`
	Stats  []MatchStat  `json:"stats"`
}

type NextFixture struct {
	Opponent   *string `json:"opponent"`
	KickoffUTC *string `json:"kickoff_utc"`
	HomeAway   *string `json:"home_away"`
}

type TableRow struct {
	Team           string `json:"team"`
	Abbreviation   string `json:"abbreviation"`
	Position       int    `json:"position"`
	Played         int    `json:"played"`
	Wins           int    `json:"wins"`
	Draws          int    `json:"draws"`
	Losses         int    `json:"losses"`
	GoalsFor       int    `json:"goals_for"`
	GoalsAgainst   int    `json:"goals_against"`
	Points         int    `json:"points"`
	GoalDifference int    `json:"goal_difference"`
	Zone           string `json:"zone"`
	Form           string `json:"form"` // oldest to newest, e.g. "WWDLW"
	TeamID         string `json:"team_id"`
	IsTeam         bool   `json:"is_team"`

	// Only in LiveTable: places gained (negative: lost), and whether the
	// team's match is on.
	Change  int  `json:"change"`
	Playing bool `json:"playing"`
}

type Idle struct {
	NextFixture NextFixture `json:"next_fixture"`
	Table       []TableRow  `json:"table"`
	FullTable   []TableRow  `json:"full_table"`
	Headlines   []string    `json:"headlines"`
}

// fillFromIdle populates the mode-independent sections from idle mode's
// payload when they're missing, so this client still shows something useful
// against a backend that predates them.
func (d *Document) fillFromIdle() {
	if d.Idle == nil {
		return
	}
	if len(d.Standings) == 0 {
		d.Standings = d.Idle.FullTable
	}
	if len(d.News) == 0 {
		for _, headline := range d.Idle.Headlines {
			d.News = append(d.News, NewsItem{Title: headline})
		}
	}
	if next := d.Idle.NextFixture; len(d.Fixtures) == 0 && next.Opponent != nil {
		match := Match{Opponent: *next.Opponent}
		if next.HomeAway != nil {
			match.HomeAway = *next.HomeAway
		}
		if next.KickoffUTC != nil {
			match.KickoffUTC = *next.KickoffUTC
		}
		d.Fixtures = []Match{match}
	}
}
