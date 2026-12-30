# team-ticker

A football ticker for the terminal: a Python backend that polls ESPN and BBC
Sport for a configured team's matches, league table and news, and a Go TUI
that displays it.

No team or league is hardcoded — the reference/default instance is
Liverpool FC / the English Premier League, but any team ESPN tracks works
by changing two settings: see [Choosing your team](#choosing-your-team).

## Architecture

```
poller.py (Docker container, polls every 15s-15m)
    -> writes ticker.json to a bind-mounted volume
        -> nginx serves it directly as a static file
            -> tui/'s team-ticker-view fetches it over HTTP every minute
```

The backend and its consumers never talk to each other directly —
`ticker.json` on disk is the entire interface. Nothing about a client
depends on how that file got there, or on what else is reading it.

This project originally drove an Adafruit Matrix Portal LED matrix. That was
retired because of the board's memory limits; the firmware and its notes are
in git history (last present at tag `matrix-portal-eol`).

## Repository layout

```
backend/     Docker container + poller.py — fetches data, writes ticker.json
tui/         Go terminal client — interactive UI, or a one-page printout
```

## Choosing your team

The team is set in the backend; the terminal client shows whichever team its
backend follows.

1. Find your league's code. Some common ones:

   | League | Code | League | Code |
   |---|---|---|---|
   | English Premier League | `eng.1` | German Bundesliga | `ger.1` |
   | English Championship | `eng.2` | Italian Serie A | `ita.1` |
   | English Women's Super League | `eng.w.1` | French Ligue 1 | `fra.1` |
   | Scottish Premiership | `sco.1` | MLS | `usa.1` |
   | Spanish LALIGA | `esp.1` | NWSL | `usa.nwsl` |

2. Find your team's id. This lists every team in a league; change `eng.1` to
   your league's code:

   ```sh
   curl -s https://site.api.espn.com/apis/site/v2/sports/soccer/eng.1/teams |
     python3 -c 'import json, sys
   for t in json.load(sys.stdin)["sports"][0]["leagues"][0]["teams"]:
       print(t["team"]["id"], t["team"]["displayName"])'
   ```

3. Put both in `backend/.env` (copy it from `backend/.env.example` if you don't
   have one). For Arsenal:

   ```sh
   TEAM_ID=359
   LEAGUE=eng.1
   LOCAL_TZ=Europe/London   # your timezone, for which matches are "today"
   BBC_TEAM_SLUG=arsenal    # optional: adds the team's BBC Sport news
   ```

   `BBC_TEAM_SLUG` is the end of the team's address on BBC Sport, e.g.
   `https://www.bbc.co.uk/sport/football/teams/arsenal`.

4. Start the backend, or apply the change to a running one, from `backend/`:

   ```sh
   docker compose up -d --build
   ```

   Add `-f docker-compose.prod.yml` after `docker compose` if that's how you run
   it. `docker compose restart` isn't enough, as it doesn't reread `.env`.

The client shows the new team the next time it refreshes.

## Configuration reference

Set via `backend/.env` (copy from `backend/.env.example`):

| Variable | Required | Default | Notes |
|---|---|---|---|
| `TEAM_ID` | No | `364` (Liverpool FC) | ESPN's numeric team id. See [Choosing your team](#choosing-your-team). |
| `LEAGUE` | No | `eng.1` | ESPN's league code. See [Choosing your team](#choosing-your-team). |
| `LOCAL_TZ` | No | `UTC` | IANA timezone name (e.g. `America/New_York`) `matchday` is judged against — a fixture is `matchday` when its kickoff falls on today's calendar date *in this timezone*, not UTC's. |
| `BBC_TEAM_SLUG` | No | `liverpool` if `TEAM_ID` is `364`, else unset | Your team's slug in BBC Sport URLs (`.../football/teams/<slug>`). Adds its BBC team feed to the news. |
| `RECORD_MATCHES` | No | `true` | Records each of the team's matches, see [Recording and replaying matches](#recording-and-replaying-matches). `false` turns it off. |
| `PUID` / `PGID` | No | `1000` / `1000` | UID/GID the container runs as — must match the host user that owns the bind-mounted `data/` directory. Check with `id <your-user>`. |
| `TICKER_JSON_PATH` | No (container-internal) | `/data/ticker.json` | Set in the Dockerfile, not `.env` — where `ticker.json` is written inside the container. Only relevant if you change the Dockerfile/compose volume layout. |
| `KUMA_PUSH_URL` | No | unset | Push-monitor URL (Uptime Kuma or compatible). See **Monitoring** below. |

`TEAM_ID`/`LEAGUE`/`LOCAL_TZ` fail fast (the poller logs and exits) if set to
something that isn't a plausible id/slug/IANA timezone name — better than
silently polling the wrong team, or misjudging "matchday", forever.

## Backend setup

Requirements: Docker and Docker Compose.

```sh
cd backend
cp .env.example .env
# edit .env — see Configuration reference above
docker compose up -d --build                              # local/dev
docker compose -f docker-compose.prod.yml up -d --build    # production
```

`ticker.json` lands in the bind-mounted `data/` directory. Serve that
directory (or just the file) over HTTP for the TUI — see
**nginx / deployment notes** below for exactly how this project does it.

Poll interval adapts to the mode just written: 15s while the team's own match
is live, 5 minutes on matchday, 15 minutes idle. It polls every 60s while only
other league matches are on (they're never refetched faster than that), wakes at each kickoff, and polls every 2 minutes
from 90 minutes before the team's own until both lineups are out. Everything besides the current
scoreboard (table, fixtures, news) is refetched at most every 10 minutes, and
if one of those sources fails its last good copy is reused for up to 6 hours.

### Running tests

```sh
cd backend
python3 -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt
python -m unittest tests.test_poller
```

## ESPN/BBC API quirks

These cost real debugging time to work out and are easy to "fix" back to
wrong later, so they're pinned down here rather than left as tribal
knowledge:

- **Standings live at a different path than you'd guess.** The scoreboard
  endpoint's sibling path, `apis/site/v2/.../standings`, returns an empty
  `{}` for at least `eng.1`. The endpoint that actually returns standings
  data is `apis/v2/.../standings` — no `site/` segment. See
  `STANDINGS_URL_TEMPLATE` in `poller.py`.
- **The team "schedule" endpoint returns only already-played matches unless
  you pass `?fixture=true`**, which returns only upcoming ones (`?season=`
  and `?half=` don't change that). Using `all` as the league slug
  (`soccer/all/teams/<id>/schedule`) covers every competition.
- **Scoreboard date ranges stopped working.** `dates=YYYYMMDD-YYYYMMDD` now
  returns a 400 ("Failed to get events endpoint") for any multi-day range;
  this silently emptied `next_fixture` until December 2026. A single day
  (`YYYYMMDD`) or a whole month (`YYYYMM`) still works.
- **A league's scoreboard never includes cup or European matches.** On the
  day of one, the poller reads that competition's scoreboard instead (see
  `current_competition_slug`).
- **Scores have two shapes**: strings on the scoreboard endpoint,
  `{"value": 2.0, ...}` objects on the team schedule. Not-yet-played
  scoreboard matches report `"0"`, not null.
- **Season statistics come from a different host**:
  `sports.core.api.espn.com/v2/.../seasons/<year>/types/<type>/teams/<id>/statistics`,
  with the year and type read from the standings response. Some of its
  derived values are wrong (save percentage `.007`, draws `0`), so the poller
  computes percentages from the underlying counts instead.
- **Player stats on the team roster are league-only**; the roster endpoint
  rejects `all` as the league slug. It also lacks minutes played, so the
  poller fetches `.../seasons/<year>/types/<type>/athletes/<id>/statistics`
  on the same host for each player who has appeared, at most hourly.
- **Other clubs' stats, squads and matches** come from the same season-stats,
  roster and schedule endpoints, with team ids from the standings: about 80
  requests, cached for an hour.
- **Standings leave out matches in progress**, and may take a while to include
  finished ones. For the live table the poller compares each club's games played
  with how many of its matches have started, so none is counted twice.
- **Expected goals per match** are only in
  `.../events/<id>/competitions/<id>/competitors/<team>/statistics` on the
  core host; the match summary leaves them out. Fetched for the team's own
  league matches, a request each, daily once settled.
- **A player's latest matches and season by competition** come from
  `site.web.api.espn.com/apis/common/v3/.../athletes/<id>/overview`, about
  200 KB per player, so only for the configured team's.
- **Past meetings of two clubs** are the `seasonseries` of an upcoming match's
  summary, fetched daily for every match on the Fixtures and Scores tabs.
- **Lineups are in the match summary's `rosters`**, which is there but has no
  players until they're announced.
- **Own goals are credited to the team they count for**, while the player
  named belongs to the other side.
- **A claimed `curl`-vs-`requests` blocking difference did not reproduce.**
  Earlier notes on this project described `curl` getting blocked (403,
  Akamai TLS fingerprinting) against these ESPN endpoints while Python's
  `requests` worked fine. Retested live against all three endpoints
  (scoreboard, standings, BBC RSS) immediately before writing this section:
  plain `curl` returned `200` consistently, no blocking observed. Not
  removing the possibility this was real under some other condition (a
  different `curl` version, a flagged IP, Akamai's detection changing
  over time) — just noting it isn't currently reproducible, so don't trust
  it as a debugging shortcut without reverifying.

## Docker / deployment notes

- **`user: "${PUID:-1000}:${PGID:-1000}"` in compose, not baked into the
  image or handled by an entrypoint privilege-drop script.** The
  Dockerfile's `ENTRYPOINT ["python", "poller.py"]` is exec-form with no
  shell or `su`/`gosu` wrapper, so `python` runs as PID 1 directly, already
  running as the UID/GID compose assigned at container start. `docker stop`'s
  SIGTERM reaches `poller.py`'s own signal handler immediately — no signal
  proxying through an intermediate process needed. Baking a UID into the
  image, or dropping privilege at runtime via an entrypoint script, would
  both complicate that for no benefit.
- **Why `PUID`/`PGID` are configurable at all, not hardcoded**: the dev
  machine and the deploy host have different `mike` UID/GID
  (`1000:1000` vs `1000:100`). A UID baked in at build time would only be
  correct on one of them by coincidence.
- **Match reports** come from `.../soccer/all/summary?event=<id>`, which finds
  a match in any competition. Each is about 400 KB, so the poller keeps only a
  condensed report (about 4 KB), refetched every 3 hours once the match is
  well over. Many matches list no referee or attendance.
- **nginx serves `ticker.json` directly as a static file** (`root
  .../data;` + `try_files $uri =404;`), not reverse-proxied — the container
  has no HTTP server of its own, it just writes a file. Two server blocks
  on the same host/port pattern used elsewhere in this homelab: HTTPS with
  a mkcert cert, and plain HTTP with **no redirect** to HTTPS (unlike every
  other `.home` site here). The missing redirect was for the retired Matrix
  Portal, which couldn't trust the cert; the TUI works with either.
- **`setfacl -m u:www-data:--x /home/mike` was required** on the deploy
  host. This was the first service there to have nginx read a file
  straight off disk under a user's home directory rather than reverse
  proxying to a container's own port — nginx (running as `www-data`) needs
  execute permission on every directory in the path down to the served
  file (`/home/mike/docker/lfc-ticker/data/ticker.json`), not just
  read permission on the file itself.

## `ticker.json` schema

`mode` plus its matching key (`idle`, `matchday` or `live`) describe the
current match state. Everything else is present in every mode, and is empty
if its source is unavailable. `idle` also carries `table`, `full_table` and
`headlines`, kept for clients older than 0.2.0.

<details>
<summary>Example (idle mode, trimmed)</summary>

```json
{
  "mode": "idle",
  "idle": {
    "next_fixture": {
      "opponent": "Nottingham Forest",
      "kickoff_utc": "2026-08-29T11:30Z",
      "home_away": "home"
    }
  },
  "team": "Liverpool",
  "league": "English Premier League",
  "standings": [
    { "team": "Liverpool", "abbreviation": "LIV", "position": 4, "played": 16,
      "wins": 8, "draws": 5, "losses": 3, "goals_for": 23, "goals_against": 16,
      "points": 29, "goal_difference": 7, "zone": "Champions League",
      "form": "DWLDW", "team_id": "364", "is_team": true }
  ],
  "fixtures": [
    { "opponent": "Hull City", "opponent_abbreviation": "HUL", "home_away": "away",
      "kickoff_utc": "2026-12-26T17:30Z", "competition": "Premier League",
      "venue": "The MKM Stadium" }
  ],
  "results": [
    { "opponent": "AFC Bournemouth", "opponent_abbreviation": "BOU", "home_away": "home",
      "kickoff_utc": "2026-12-16T20:00Z", "competition": "Carabao Cup",
      "venue": "Anfield", "score": { "team": 4, "opponent": 2 } }
  ],
  "league_matches": [
    { "home": "Hull City", "away": "Tottenham Hotspur", "home_id": "306", "away_id": "367",
      "home_score": 2, "away_score": 0,
      "kickoff_utc": "2026-12-14T20:00Z", "state": "post", "status_detail": "FT",
      "is_team": false }
  ],
  "season_stats": [
    { "title": "Attack", "stats": [
      { "label": "Expected goals", "value": "28.1", "per_game": "1.75",
        "number": 1.75, "better": "high" } ] }
  ],
  "players": [
    { "name": "Alexander Isak", "jersey": "9", "position": "F", "appearances": 15,
      "starts": 15, "minutes": 1236, "goals": 7, "assists": 0, "shots": 42, "shots_on_target": 18,
      "yellow_cards": 1, "red_cards": 0, "saves": 0 }
  ],
  "teams": {
    "359": { "name": "Arsenal", "abbreviation": "ARS",
             "season_stats": [ ... ], "stats_played": 16, "players": [ ... ],
             "results": [ ... ], "fixtures": [ ... ] }
  },
  "league_averages": [ ... ],
  "leaders": {
    "goals": [ { "player": "Erling Haaland", "team": "Manchester City", "value": 15,
                 "matches": 16, "is_team": false } ],
    "assists": [ ... ]
  },
  "news": [
    { "title": "...", "summary": "...", "url": "https://...", "source": "BBC",
      "published": "2026-12-21T12:01:07Z", "is_team": true }
  ],
  "generated_at": "2026-12-21T19:14:19Z"
}
```

`form` reads oldest to newest. In season stats, `number` is a per-game
figure or percentage that's comparable between teams, and `better` says
whether `"high"` or `"low"` is better (`null` when neither). `teams` has
every league club's season stats and squad by ESPN team id (only the
configured team's squad has minutes), and its last five `results` and next
five `fixtures` in all competitions, shaped like the top-level ones. `stats_played` is how many matches those
stats cover: ESPN adds a match to them many hours after the table, and
per-game figures are worked out from it. `league_averages` averages the
clubs' season stats. `live_table` is `standings` with the
scores of matches in progress added, and `change` (places gained, or lost if
negative) and `playing` in each row; it's empty when there's nothing to add.
`match_reports` has the lineups, game log and statistics of each
started match in `league_matches`, `results`, `live` and `matchday`, by
`event_id`; an event's
`side` is `home` or `away`, `other_player` is who assisted or went off, and a
stat's `ahead` is the side with the better figure. Matches about to start are there
too once a lineup is out; `lineups` is `null` until then, and has `formation`,
`starters` and `bench` for `home` and `away`. The file is written as compact JSON.

`player_pages` has more on the configured team's players, by the `id` in
`players`: `stats` (league season; `rate` is per 90 minutes or a success rate),
`competitions` and `matches` (the latest, newest first). `trends` has lists per
club, by team id, with an entry for each league match finished: `positions`
(at the end of that day), running totals `points`, `goals_for` and
`goals_against`, and for the configured team `expected_goals` and
`expected_against` in each match. They're worked out from results, so they
leave out points deductions, and are empty for leagues with more than one
table. `head_to_head` has the clubs' last meetings by upcoming match's
`event_id`.

`mode` is `"live"` or `"matchday"` instead, with a differently-shaped
top-level key to match:

```json
{ "mode": "live", "live": {
  "opponent": "...", "home_away": "home",
  "score": { "team": 2, "opponent": 1 },
  "clock": "67'", "period": 2, "status_detail": "2nd Half",
  "events": [ { "kind": "goal", "clock": "37'", "player": "...", "side": "team" } ],
  "stats": [ { "label": "Possession", "team": "58%", "opponent": "42%" } ]
}}
```

```json
{ "mode": "matchday", "matchday": {
  "opponent": "...", "home_away": "away",
  "kickoff_utc": "2026-08-29T11:30Z"
}}
```

`matchday` gets a `final_score` key instead of `kickoff_utc` once the match
has finished, plus the same `events` and `stats` lists as `live`. `kind` is `goal`,
`penalty`, `own_goal` or `red_card`.

</details>

## Terminal client (`tui/`)

`team-ticker-view` is a Go terminal app that shows `ticker.json` from a
running backend and refreshes itself every minute.

| Tab | Shows |
|---|---|
| 1 Overview | Current or next match, table, fixtures, results, top news |
| 2 Table | Full table with W/D/L, goals, form, and qualification/relegation zones. While league matches are on it's the table as it stands: `●` marks the teams playing, `▲`/`▼` places gained and lost. `enter` opens the selected club's season stats with league ranks and averages, its squad, and its last five and next five matches in all competitions (right of the squad, or above it in a window narrower than about 125); from there, players and charts open as on Team Stats |
| 3 News | ESPN and BBC stories, newest first, with summaries; `★` marks team news |
| 4 Fixtures | The team's upcoming matches and results in all competitions; `enter` opens the same match pages as Scores (upcoming matches need a league opponent) |
| 5 Scores | League matches from the last 8 days and next 10, opening at today, which is boxed (empty when there are no matches); `enter` opens the selected match: a started one's game log, updating while it's on (goals with running score, cards, substitutions) and match stats (the better figure in green), with the lineups; otherwise both clubs' last five results, their last meetings, and their season stats side by side with the league average, and the lineups once they're out, about an hour before kick-off |
| 6 Team Stats | Matches played, and team season stats with each figure's league rank by season total (or percentage) and the league average per game (green better, red worse), and the squad's league stats including minutes (`s` changes the sort; the sorted column's header is underlined). `↓` scrolls to the squad and then selects a player, and `enter` opens their page: latest matches, season by competition, and detailed league figures per 90 minutes (just the basics for other clubs' players). `c` charts the season match by match: position, points against the leaders', and goals for and against with expected goals |
| 7 League Stats | The league's top scorers and assists, and every club ranked by any team stat (goals, fouls, foul differential, ...), with its matches played (`Pl`): `↑`/`↓` pick a category, `s` switches between ranking by season total (the default) and per game, `PgUp`/`PgDn` scroll the ranking. Percentages and completion rates are always ranked by percentage |

During and after a match, Overview also shows both teams' match stats
(possession, shots, passing, crosses, tackles, fouls, cards and more) under the
score, in two columns if the window is at least 107 wide.

Keys: `1`–`7` or `tab` to switch, `↑`/`↓` (or `j`/`k`), `PgUp`/`PgDn` and
`g`/`G` to scroll, `r` to refresh, `q` to quit. In News, `enter` opens the
story in your browser and `t` toggles team news only. The version is in the
bottom right corner when the window has room for it.

`?` opens a help page: the keys, what the stats, ranks and colours mean, and an
about section with where the data comes from and how often it's checked.

While it's open, the TUI rings the terminal bell and sends a desktop
notification (`notify-send` on Linux) for your team's lineup, kick-offs, goals, red
cards and full time, in any competition.

`a` opens the alerts and delay panel. The top right corner shows its settings
on every tab, and they're all remembered:

- **Stream delay** keeps everything shown (scores, game logs and alerts) at least
  that far behind, so it doesn't get ahead of your stream. `←`/`→` change it by a
  second, or type the seconds and press `enter`. `+` and `-` also nudge it from any
  tab. It counts from when the backend read the data.
- **All alerts** on or off; turning them on sends a test one.
- **This match** mutes the open or selected match, or else the one that's on or
  next. `m` does the same without the panel. Fixtures marks muted matches.

During a match,
`enter` on Overview opens its game log, or its lineups shortly before. Alerts trail the match by up to about
half a minute (kick-offs a little more), on top of ESPN's own delay. In Table, Fixtures and Scores,
`↑`/`↓` select a row and `enter` opens its page; `esc` goes back.

### Installing

#### Option 1: download the `.deb` (Debian or Ubuntu, amd64)

Get the latest from [Releases](https://github.com/malawto/team-ticker/releases/latest),
then install it, with the version you downloaded:

```sh
sudo apt install ./team-ticker-view_0.19.0_amd64.deb
```

GitHub builds and releases one whenever `main` gets a new `version` in
`tui/main.go`.

#### Option 2: build and run directly

Requires Go 1.24+, as does option 3.

```sh
cd tui
go build -o team-ticker-view .
./team-ticker-view -set-url http://lfc-ticker.home/ticker.json   # save it once...
./team-ticker-view                                               # ...then just run it
```

#### Option 3: build a `.deb` package (system-wide)

```sh
cd tui
./build-deb.sh
sudo apt install "./team-ticker-view_$(./team-ticker-view -version)_amd64.deb"
```

Installs `team-ticker-view` to `/usr/bin` for all users on the machine.
It doesn't install a desktop entry or icon.

### Usage

The URL is resolved in this order: the `-url` flag (a one-off override,
not saved), then the `TICKER_URL` environment variable, then the saved
setting at `~/.config/team-ticker-view/env`. If none of those are set,
it prompts once on stdin and saves your answer for next time — same
first-run convention as nyt-term's API key prompt. `-set-url <url>` saves
without fetching, for scripted setup.

With `-once`, or whenever output isn't a terminal (a pipe, `watch`), it prints
a single page and exits instead of starting the interactive UI.

The "updated Xm ago" line turns into a warning once `generated_at` is older
than 35 minutes, since the backend's own slowest poll interval is 15 minutes
(idle mode) — see `POLL_INTERVAL_BY_MODE` in `poller.py` — so anything well
past that means the poller likely isn't running, not just between cycles.

**If `lfc-ticker.home` (or your equivalent `.home` hostname) fails to
resolve** with `dial tcp: lookup ... no such host` even though
`resolvectl status` lists your Pi-hole (or other LAN DNS) as one of the
link's servers: systemd-resolved doesn't know that server is authoritative
for `.home` and falls back to a public resolver, which returns NXDOMAIN.
Fix by adding a routing-only domain and clearing the resulting negative
cache entry:

```sh
sudo resolvectl domain <interface> '~home'   # e.g. enp4s0 — see `resolvectl status`
sudo systemctl restart systemd-resolved      # flush-caches alone did not clear
                                              # the stale NXDOMAIN on the machine
                                              # this was first hit on; a full
                                              # restart did.
resolvectl query lfc-ticker.home             # should now return an address
```

### Recording and replaying matches

The backend records every `ticker.json` it writes during each of the team's
matches, from 90 minutes before kick-off until an hour after it, to
`data/recordings/<date>-<event id>.jsonl`. The last 10 are kept. Copy one over
and play it back:

```sh
team-ticker-view -replay 2026-12-30-401879194.jsonl            # 10 times the speed
team-ticker-view -replay <file> -speed 60 -from 1h30m          # from about kick-off
team-ticker-view -replay <file> -from 2h -once                 # one page
```

A replay sends alerts as the match did. It ignores your saved delay and muted
matches, and changes nothing you've saved. Each line of the file has only what
changed since the one before; `ticker.OpenRecording` reads them, in tests too.
A recording holds what the backend wrote, not ESPN's responses, so it shows
that the backend got something wrong but can't rerun it.

### Development

```sh
cd tui
go build ./...
go vet ./...
go test ./...
```

## Monitoring

Set `KUMA_PUSH_URL` to an Uptime Kuma (or compatible) push-monitor URL.
Every cycle that successfully writes `ticker.json` pushes `status=up`;
a cycle that fails pushes an explicit `status=down` with a short failure
message *before* the poller's own backoff/retry kicks in, rather than
relying on Kuma's own timeout detection alone to notice a dead poller. A
failed heartbeat push is logged and swallowed — monitoring must never be
able to take down the primary polling function.

Uptime Kuma's own monitor-side check/retry window (configured in the Kuma
web UI, not this repo) should be set longer than the poller's longest gap
between pushes — 900s in idle mode — to avoid false "down" alerts between
legitimate heartbeats.

## Where secrets live

`backend/.env` and the Uptime Kuma push URL are stored in 1Password — not
reproduced here. Only `backend/.env.example` is committed; the real file is
gitignored.
