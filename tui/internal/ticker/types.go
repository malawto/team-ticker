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

	Team          string        `json:"team"`
	League        string        `json:"league"`
	Standings     []TableRow    `json:"standings"`
	Fixtures      []Match       `json:"fixtures"`
	Results       []Match       `json:"results"`
	LeagueMatches []LeagueMatch `json:"league_matches"`
	News          []NewsItem    `json:"news"`

	GeneratedAt string `json:"generated_at"`
}

// Match is one of the team's own fixtures or results. Score is only set for
// results.
type Match struct {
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
	Home         string `json:"home"`
	Away         string `json:"away"`
	HomeScore    *int   `json:"home_score"`
	AwayScore    *int   `json:"away_score"`
	KickoffUTC   string `json:"kickoff_utc"`
	State        string `json:"state"`
	StatusDetail string `json:"status_detail"`
	IsTeam       bool   `json:"is_team"`
}

type NewsItem struct {
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	URL       string `json:"url"`
	Source    string `json:"source"`
	Published string `json:"published"`
	IsTeam    bool   `json:"is_team"`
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
	Opponent     string `json:"opponent"`
	HomeAway     string `json:"home_away"`
	Score        Score  `json:"score"`
	Clock        string `json:"clock"`
	Period       *int   `json:"period"`
	StatusDetail string `json:"status_detail"`

	Events []MatchEvent `json:"events"`
}

type Matchday struct {
	Opponent   string `json:"opponent"`
	HomeAway   string `json:"home_away"`
	KickoffUTC string `json:"kickoff_utc,omitempty"`
	FinalScore *Score `json:"final_score,omitempty"`

	Events []MatchEvent `json:"events"`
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
	IsTeam         bool   `json:"is_team"`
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
