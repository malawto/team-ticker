"""team-ticker poller.

Fetches the configured team's current fixture status from ESPN's
(unofficial) soccer scoreboard API, determines whether a match is live,
upcoming/just-finished today ("matchday"), or there's no match today
("idle"), and writes the result to ticker.json. Alongside that, in every
mode, it writes the league table, the team's fixtures and results across all
competitions, recent/upcoming league scores, merged ESPN + BBC news, and
season statistics for the team, its players and the league's leaders. Live
and finished matches also carry both teams' match statistics.

Which team/league to track is configured via the TEAM_ID and LEAGUE
environment variables (see .env.example) — this module has no team baked in.
The defaults (364 / eng.1, i.e. Liverpool / English Premier League) are just
the reference instance this project was built against, not the only
supported team.

By default this runs as a long-lived loop (the container's main process),
polling at an interval that depends on the mode just written — see
POLL_INTERVAL_BY_MODE. Pass --once (or set RUN_ONCE=true) for a single
fetch-detect-write cycle that exits immediately, useful for local testing.
SIGTERM/SIGINT (e.g. `docker stop`) trigger a clean shutdown rather than
waiting out the current sleep.
"""

from __future__ import annotations

import html
import json
import logging
import os
import re
import signal
import sys
import threading
import time
import xml.etree.ElementTree as ET
from collections import Counter
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from email.utils import parsedate_to_datetime
from typing import Any, Callable, Optional
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

import requests
from dotenv import load_dotenv
from requests.adapters import HTTPAdapter
from urllib3.util.retry import Retry

# Reference instance this project was built against — not the only
# supported team. Override via the TEAM_ID / LEAGUE env vars (see
# .env.example).
DEFAULT_TEAM_ID = "364"  # Liverpool FC
DEFAULT_LEAGUE = "eng.1"  # English Premier League

# "matchday" is judged against the calendar date in this timezone, not UTC —
# a fixture ESPN timestamps as, say, 2026-08-28T01:00Z is still "today" to a
# viewer several hours behind UTC. Defaults to UTC (i.e. today's prior
# behavior) so this is opt-in via LOCAL_TZ, not assumed for every deployment.
DEFAULT_LOCAL_TZ = "UTC"

SCOREBOARD_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/{league}/scoreboard"
)

# Note the different path prefix from SCOREBOARD_URL_TEMPLATE — the
# apis/site/v2 standings endpoint (mirroring the scoreboard path) returns an
# empty object for eng.1; this apis/v2 path is the one that actually returns
# standings data (verified against the real API).
STANDINGS_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/v2/sports/soccer/{league}/standings"
)

# General football news, not per-league — BBC doesn't offer a per-league feed,
# but does have per-team ones (see BBC_TEAM_SLUG in .env.example).
HEADLINES_URL = "https://feeds.bbci.co.uk/sport/football/rss.xml"
BBC_TEAM_FEED_URL_TEMPLATE = (
    "https://feeds.bbci.co.uk/sport/football/teams/{slug}/rss.xml"
)
DEFAULT_BBC_TEAM_SLUG = "liverpool"  # only applied when TEAM_ID is the default

ESPN_NEWS_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/{league}/news"
)

# The "all" league slug covers every competition (league, cups, Europe).
# Without `fixture=true` this endpoint only returns already-played matches;
# with it, only upcoming ones.
TEAM_SCHEDULE_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/all/teams/"
    "{team_id}/schedule"
)

ROSTER_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/{league}/teams/"
    "{team_id}/roster"
)
LEADERS_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/{league}/statistics"
)
SUMMARY_URL_TEMPLATE = (
    "https://site.api.espn.com/apis/site/v2/sports/soccer/{league}/summary"
)
# The only source of whole-season team statistics found; it needs the season
# year and type, which come from the standings response.
SEASON_STATS_URL_TEMPLATE = (
    "https://sports.core.api.espn.com/v2/sports/soccer/leagues/{league}/"
    "seasons/{year}/types/{season_type}/teams/{team_id}/statistics"
)
# Per-player season stats. The roster above lacks minutes played, so this
# is fetched once per player who has appeared; they change only after a
# match, so they're refreshed less often than the other extras.
ATHLETE_STATS_URL_TEMPLATE = (
    "https://sports.core.api.espn.com/v2/sports/soccer/leagues/{league}/"
    "seasons/{year}/types/{season_type}/athletes/{athlete_id}/statistics"
)
# A player's latest matches and season by competition.
ATHLETE_OVERVIEW_URL_TEMPLATE = (
    "https://site.web.api.espn.com/apis/common/v3/sports/soccer/{league}/"
    "athletes/{athlete_id}/overview"
)
# One club's statistics from one match: the only source of expected goals
# per match, which the match summary leaves out.
MATCH_TEAM_STATS_URL_TEMPLATE = (
    "https://sports.core.api.espn.com/v2/sports/soccer/leagues/{league}/"
    "events/{event_id}/competitions/{event_id}/competitors/{team_id}/statistics"
)
ATHLETE_STATS_TTL_SECONDS = 60 * 60
# Every other club's season stats, squad and matches, for the drill-downs and
# league averages: about 80 requests, so refreshed hourly like the per-player
# stats.
OTHER_TEAMS_TTL_SECONDS = 60 * 60
# Match reports (events and statistics) for recent finished matches: about
# 30, each its own request. They rarely change once a match is well over, but
# ESPN corrects details in the first hours.
MATCH_REPORT_TTL_SECONDS = 3 * 60 * 60
MATCH_REPORT_SETTLES_AFTER = timedelta(hours=6)  # from kickoff
# Lineups come out about an hour before kickoff. From this long before it, look
# for them, and poll this often until the team's own are there.
LINEUP_WINDOW = timedelta(minutes=90)
POLL_INTERVAL_LINEUPS = 120
LEADERS_LIMIT = 10
# Past meetings of two clubs hardly ever change.
HEAD_TO_HEAD_TTL_SECONDS = 24 * 60 * 60
# A match's expected goals can come late or be corrected for a day or two.
MATCH_XG_SETTLES_AFTER = timedelta(days=2)

# League-wide matches come from the scoreboard one month at a time: ESPN
# rejects multi-day `dates=YYYYMMDD-YYYYMMDD` ranges with a 400, but
# `dates=YYYYMM` works. The lookback has to be long enough to find each
# team's last FORM_LENGTH league matches.
LEAGUE_LOOKBACK_DAYS = 45
# How many matches each club had completed in the months before that, which
# the live table needs, hardly changes.
COMPLETED_TTL_SECONDS = 24 * 60 * 60
# How long after kickoff the standings may still be missing a match.
STANDINGS_LAG = timedelta(hours=6)
LEAGUE_SCORES_PAST_DAYS = 8
LEAGUE_SCORES_FUTURE_DAYS = 10
FORM_LENGTH = 5
TEAM_PAGE_MATCHES = 5  # each, of a club's latest results and next fixtures

FIXTURES_LIMIT = 15
RESULTS_LIMIT = 15
NEWS_LIMIT = 30  # each, for team news and for general news
ESPN_NEWS_FETCH_LIMIT = 30

# Everything besides the live score changes slowly, so it isn't refetched on
# every live cycle. If a source fails, its last good copy is reused for
# up to EXTRAS_MAX_STALE_SECONDS before being dropped.
EXTRAS_TTL_SECONDS = 600
EXTRAS_MAX_STALE_SECONDS = 6 * 3600
# The team's own scoreboard is refetched every cycle. A failed fetch reuses the
# last copy, but only briefly: an old one would pass for the current score.
SCOREBOARD_MAX_STALE_SECONDS = 180

# How long after kickoff a match still counts as "on" even if the local
# calendar date has since rolled over.
MATCH_WINDOW = timedelta(hours=4)

# While a league match is on, its day's scoreboard and its report are
# refetched every minute. The TTL is just under POLL_INTERVAL_LEAGUE_LIVE, so
# a cycle at that rate never skips them, while the faster cycles of the team's
# own match mostly do. A failed fetch still reuses the last good copy.
LIVE_TTL_SECONDS = 50
# ESPN's scoreboard days run on US Eastern time.
SCOREBOARD_TZ = ZoneInfo("America/New_York")
# After a scheduled kickoff, poll every minute for this long waiting for
# the match to show as started.
KICKOFF_GRACE = timedelta(minutes=30)

# How many places above/below the configured team to include in idle mode's
# table slice, and how many headlines to surface.
TABLE_CONTEXT_SIZE = 2
HEADLINES_LIMIT = 5

USER_AGENT = "team-ticker-poller/0.1 (+https://github.com/mikelawton/team-ticker)"

# Local default; containers override via the TICKER_JSON_PATH env var to
# point at a volume-mounted path (e.g. /data/ticker.json) instead of baking
# the output into the image filesystem.
DEFAULT_TICKER_JSON_PATH = "ticker.json"

REQUEST_TIMEOUT_SECONDS = 10

# Poll interval after a cycle lands on each mode — matches ESPN data's
# actual update cadence: live scores move fast, a scheduled/finished match
# doesn't change for a while, and idle (table/headlines) changes slower still.
# "live" is the team's own match; ESPN lets its responses be cached for 5 to 10
# seconds, so polling much faster would gain little.
POLL_INTERVAL_LIVE = 15
POLL_INTERVAL_LEAGUE_LIVE = 60  # while only other league matches are on
POLL_INTERVAL_MATCHDAY = 300
POLL_INTERVAL_IDLE = 900

POLL_INTERVAL_BY_MODE = {
    "live": POLL_INTERVAL_LIVE,
    "matchday": POLL_INTERVAL_MATCHDAY,
    "idle": POLL_INTERVAL_IDLE,
}

# Backoff after a cycle raises unexpectedly (vs. the fetch functions' own
# None-on-failure handling, which doesn't raise): starts short, doubles each
# consecutive failure, capped at the idle interval so a persistently broken
# dependency doesn't get hammered in a tight loop.
INITIAL_BACKOFF_SECONDS = 10
MAX_BACKOFF_SECONDS = POLL_INTERVAL_IDLE

# Recordings of the team's matches, in a directory beside ticker.json. Each is
# around 10 to 20 MB; the oldest are deleted.
RECORDINGS_DIR = "recordings"
RECORDINGS_KEPT = 10
# Recording goes on this long after the match was last seen on, which also
# covers it dropping out of the document for a while by mistake.
RECORD_AFTER = timedelta(hours=1)

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s %(levelname)s %(message)s",
)
log = logging.getLogger("poller")


# --------------------------------------------------------------------------
# Configuration
# --------------------------------------------------------------------------


@dataclass(frozen=True)
class Config:
    team_id: str
    league: str
    scoreboard_url: str
    standings_url: str
    ticker_json_path: str
    kuma_push_url: Optional[str]
    local_tz: ZoneInfo
    bbc_team_slug: Optional[str] = None
    record_matches: bool = True


def load_config() -> Config:
    """Load TEAM_ID/LEAGUE from the environment (via .env if present).

    Fails fast (logs and exits) on an unset/invalid TEAM_ID rather than
    letting a doomed API call fail confusingly downstream.
    """
    load_dotenv()

    team_id = os.environ.get("TEAM_ID", DEFAULT_TEAM_ID).strip()
    league = os.environ.get("LEAGUE", DEFAULT_LEAGUE).strip()
    local_tz_name = os.environ.get("LOCAL_TZ", DEFAULT_LOCAL_TZ).strip()

    if not team_id or not team_id.isdigit():
        log.error(
            "TEAM_ID is unset or invalid (%r) — set TEAM_ID in your .env or "
            "environment to your team's numeric ESPN team id.",
            team_id,
        )
        sys.exit(1)

    if not league:
        log.error(
            "LEAGUE is unset — set LEAGUE in your .env or environment to "
            "your league's ESPN slug (e.g. eng.1)."
        )
        sys.exit(1)

    try:
        local_tz = ZoneInfo(local_tz_name) if local_tz_name else ZoneInfo(
            DEFAULT_LOCAL_TZ
        )
    except (ZoneInfoNotFoundError, ValueError):
        log.error(
            "LOCAL_TZ is unset or invalid (%r) — set LOCAL_TZ in your .env "
            "to an IANA timezone name (e.g. America/New_York).",
            local_tz_name,
        )
        sys.exit(1)

    # Optional: without it, news still includes ESPN's team feed.
    bbc_team_slug = os.environ.get("BBC_TEAM_SLUG", "").strip()
    if not bbc_team_slug and team_id == DEFAULT_TEAM_ID:
        bbc_team_slug = DEFAULT_BBC_TEAM_SLUG

    return Config(
        team_id=team_id,
        league=league,
        scoreboard_url=SCOREBOARD_URL_TEMPLATE.format(league=league),
        standings_url=STANDINGS_URL_TEMPLATE.format(league=league),
        ticker_json_path=os.environ.get(
            "TICKER_JSON_PATH", DEFAULT_TICKER_JSON_PATH
        ).strip(),
        # Optional: this is a generic tool, not everyone deploying it uses
        # Uptime Kuma. Unset -> push_kuma_heartbeat() is a no-op, no error,
        # no warning spam - this isn't a fail-fast field like TEAM_ID.
        kuma_push_url=os.environ.get("KUMA_PUSH_URL", "").strip() or None,
        local_tz=local_tz,
        bbc_team_slug=bbc_team_slug or None,
        record_matches=os.environ.get("RECORD_MATCHES", "").strip().lower()
        not in ("0", "false", "no"),
    )


# --------------------------------------------------------------------------
# HTTP fetching
# --------------------------------------------------------------------------


def make_session() -> requests.Session:
    session = requests.Session()
    session.headers.update(
        {
            "User-Agent": USER_AGENT,
            "Accept": "application/json",
        }
    )

    # The session (and its pooled connections) is reused for the container's
    # whole lifetime across cycles up to POLL_INTERVAL_BY_MODE['idle'] apart
    # (see run_loop) - long enough that a remote server/CDN can close an
    # idle keep-alive connection before we reuse it. Observed live against
    # BBC's feed: reliably every other idle cycle (~every 30 min) failed
    # with RemoteDisconnected, alternating with a fresh connection
    # succeeding - the signature of a stale pooled connection, not a real
    # outage. Retrying once on a fresh connection (only for connect/read
    # errors, not on any actual HTTP status - status_forcelist stays unset
    # so 4xx/5xx responses are still handled by fetch_json/fetch_text's own
    # raise_for_status(), not silently retried here) fixes that without
    # masking real failures.
    retry = Retry(total=2, backoff_factor=0.5, allowed_methods=frozenset(["GET"]))
    adapter = HTTPAdapter(max_retries=retry)
    session.mount("https://", adapter)
    session.mount("http://", adapter)

    return session


def fetch_json(
    session: requests.Session, url: str, params: Optional[dict] = None
) -> Optional[dict]:
    """Fetch and parse a JSON endpoint. Returns None on any failure."""
    log.info("fetching %s params=%s", url, params)
    try:
        response = session.get(url, params=params, timeout=REQUEST_TIMEOUT_SECONDS)
        response.raise_for_status()
    except requests.RequestException as exc:
        log.error("fetch failed for %s: %s", url, exc)
        return None

    try:
        return response.json()
    except ValueError as exc:
        log.error("could not parse JSON from %s: %s", url, exc)
        return None


def fetch_text(
    session: requests.Session, url: str, params: Optional[dict] = None
) -> Optional[str]:
    """Fetch a URL and return its raw response body. Returns None on failure."""
    log.info("fetching %s params=%s", url, params)
    try:
        response = session.get(url, params=params, timeout=REQUEST_TIMEOUT_SECONDS)
        response.raise_for_status()
    except requests.RequestException as exc:
        log.error("fetch failed for %s: %s", url, exc)
        return None
    return response.text


def fetch_scoreboard(session: requests.Session, scoreboard_url: str) -> Optional[dict]:
    return fetch_json(session, scoreboard_url)


def fetch_standings(session: requests.Session, standings_url: str) -> Optional[dict]:
    return fetch_json(session, standings_url)


def fetch_headlines_xml(
    session: requests.Session, headlines_url: str = HEADLINES_URL
) -> Optional[str]:
    return fetch_text(session, headlines_url)


def push_kuma_heartbeat(
    session: requests.Session, kuma_push_url: Optional[str], status: str, msg: str
) -> None:
    """Push a heartbeat to an Uptime Kuma (or compatible) push monitor.

    No-op if kuma_push_url is unset - KUMA_PUSH_URL is optional, most
    deployments of this generic tool won't use Uptime Kuma at all. A failed
    push is logged and swallowed like every other network call in this
    module: monitoring is secondary and must never be able to take down the
    primary polling function.
    """
    if not kuma_push_url:
        return
    try:
        session.get(
            kuma_push_url,
            params={"status": status, "msg": msg[:200], "ping": ""},
            timeout=REQUEST_TIMEOUT_SECONDS,
        )
    except requests.RequestException as exc:
        log.error("Kuma heartbeat push failed: %s", exc)


def league_months(now: datetime) -> list[str]:
    """The YYYYMM values covering the league lookback/lookahead window."""
    day = (now - timedelta(days=LEAGUE_LOOKBACK_DAYS)).date().replace(day=1)
    last = (now + timedelta(days=LEAGUE_SCORES_FUTURE_DAYS)).date()
    months = []
    while day <= last:
        months.append(f"{day:%Y%m}")
        day = (day + timedelta(days=32)).replace(day=1)
    return months


def earlier_season_months(standings_data: Optional[dict], now: datetime) -> Optional[list[str]]:
    """The season's YYYYMM months before league_months; None if the standings
    don't say when it started."""
    start = _parse_utc(((standings_data or {}).get("season") or {}).get("startDate"))
    if start is None:
        return None
    first = league_months(now)[0]
    day = max(start.date(), (now - timedelta(days=366)).date()).replace(day=1)
    months = []
    while f"{day:%Y%m}" < first:
        months.append(f"{day:%Y%m}")
        day = (day + timedelta(days=32)).replace(day=1)
    return months


class ExtrasCache:
    """Raw payloads for everything except the current scoreboard.

    Each source is refreshed at most every EXTRAS_TTL_SECONDS, and falls back
    to its last good copy when a refresh fails — one flaky feed shouldn't
    blank a section that was fine a few minutes ago.
    """

    def __init__(self, clock: Callable[[], float] = time.monotonic) -> None:
        self._clock = clock
        self._entries: dict[str, tuple[float, Any]] = {}

    def get(
        self,
        key: str,
        fetch: Callable[[], Any],
        ttl: float = EXTRAS_TTL_SECONDS,
        max_stale: float = EXTRAS_MAX_STALE_SECONDS,
    ) -> Any:
        now = self._clock()
        cached = self._entries.get(key)
        if cached and now - cached[0] < ttl:
            return cached[1]

        value = fetch()
        if value is not None:
            self._entries[key] = (now, value)
            return value
        if cached and now - cached[0] < max_stale:
            log.warning("reusing last good copy of %s", key)
            return cached[1]
        return None


def fetch_team_matches(
    session: requests.Session, team_id: str, params: Optional[dict]
) -> Optional[list[dict]]:
    """A club's schedule, normalized so that the cache doesn't hold every
    club's raw one, about 250 KB each. None if the fetch failed."""
    data = fetch_json(
        session, TEAM_SCHEDULE_URL_TEMPLATE.format(team_id=team_id), params=params
    )
    return None if data is None else team_matches(data, team_id)


def fetch_extras(
    session: requests.Session, config: Config, cache: ExtrasCache, now: datetime
) -> dict:
    schedule_url = TEAM_SCHEDULE_URL_TEMPLATE.format(team_id=config.team_id)
    news_url = ESPN_NEWS_URL_TEMPLATE.format(league=config.league)

    extras = {
        "standings": cache.get(
            "standings", lambda: fetch_standings(session, config.standings_url)
        ),
        "fixtures": cache.get(
            "fixtures",
            lambda: fetch_json(session, schedule_url, params={"fixture": "true"}),
        ),
        "results": cache.get("results", lambda: fetch_json(session, schedule_url)),
        "espn_team_news": cache.get(
            "espn_team_news",
            lambda: fetch_json(
                session,
                news_url,
                params={"team": config.team_id, "limit": ESPN_NEWS_FETCH_LIMIT},
            ),
        ),
        "espn_league_news": cache.get(
            "espn_league_news",
            lambda: fetch_json(
                session, news_url, params={"limit": ESPN_NEWS_FETCH_LIMIT}
            ),
        ),
        "bbc_news": cache.get("bbc_news", lambda: fetch_headlines_xml(session)),
        "bbc_team_news": None,
        "roster": cache.get(
            "roster",
            lambda: fetch_json(
                session,
                ROSTER_URL_TEMPLATE.format(league=config.league, team_id=config.team_id),
            ),
        ),
        "leaders": cache.get(
            "leaders",
            lambda: fetch_json(
                session, LEADERS_URL_TEMPLATE.format(league=config.league)
            ),
        ),
        "season_stats": None,
        "athlete_stats": {},
        "team_stats": {},
        "team_rosters": {},
        "team_matches": {},
        "match_reports": {},
        "completed_earlier": None,
        "earlier_matches": None,
        "match_xg": {},
        "head_to_head": {},
        "athlete_overviews": {},
        "league_months": [
            cache.get(
                f"league_{month}",
                lambda month=month: fetch_json(
                    session, config.scoreboard_url, params={"dates": month}
                ),
            )
            for month in league_months(now)
        ],
    }
    earlier = earlier_season_months(extras["standings"], now)
    if earlier is not None:
        # Normalized, so that the cache doesn't hold months of raw scoreboards.
        months = [
            cache.get(
                f"matches_{month}",
                lambda month=month: month_matches(
                    fetch_json(session, config.scoreboard_url, params={"dates": month}),
                    config.team_id,
                ),
                ttl=COMPLETED_TTL_SECONDS,
            )
            for month in earlier
        ]
        if None not in months:
            extras["earlier_matches"] = sum(months, [])
            extras["completed_earlier"] = dict(_completed(extras["earlier_matches"]))
    season = season_of(extras["standings"])
    if season:
        season_stats_url = SEASON_STATS_URL_TEMPLATE.format(
            league=config.league, team_id=config.team_id, **season
        )
        extras["season_stats"] = cache.get(
            "season_stats", lambda: fetch_json(session, season_stats_url)
        )
        for other_id in standings_team_ids(extras["standings"]):
            if other_id == str(config.team_id):
                extras["team_stats"][other_id] = extras["season_stats"]
                extras["team_rosters"][other_id] = extras["roster"]
                extras["team_matches"][other_id] = team_matches(
                    extras["results"], other_id
                ) + team_matches(extras["fixtures"], other_id)
                continue
            stats_url = SEASON_STATS_URL_TEMPLATE.format(
                league=config.league, team_id=other_id, **season
            )
            roster_url = ROSTER_URL_TEMPLATE.format(league=config.league, team_id=other_id)
            extras["team_stats"][other_id] = cache.get(
                f"team_stats_{other_id}",
                lambda url=stats_url: fetch_json(session, url),
                ttl=OTHER_TEAMS_TTL_SECONDS,
            )
            extras["team_rosters"][other_id] = cache.get(
                f"team_roster_{other_id}",
                lambda url=roster_url: fetch_json(session, url),
                ttl=OTHER_TEAMS_TTL_SECONDS,
            )
            extras["team_matches"][other_id] = [
                match
                for kind, params in (("results", None), ("fixtures", {"fixture": "true"}))
                for match in cache.get(
                    f"team_{kind}_{other_id}",
                    lambda other_id=other_id, params=params: fetch_team_matches(
                        session, other_id, params
                    ),
                    ttl=OTHER_TEAMS_TTL_SECONDS,
                )
                or []
            ]
        for athlete_id in played_athlete_ids(extras["roster"]):
            athlete_url = ATHLETE_STATS_URL_TEMPLATE.format(
                league=config.league, athlete_id=athlete_id, **season
            )
            extras["athlete_stats"][athlete_id] = cache.get(
                f"athlete_{athlete_id}",
                lambda url=athlete_url: fetch_json(session, url),
                ttl=ATHLETE_STATS_TTL_SECONDS,
            )
            overview_url = ATHLETE_OVERVIEW_URL_TEMPLATE.format(
                league=config.league, athlete_id=athlete_id
            )
            # Condensed, as a raw one is about 200 KB.
            extras["athlete_overviews"][athlete_id] = cache.get(
                f"athlete_overview_{athlete_id}",
                lambda url=overview_url: player_overview(fetch_json(session, url)),
                ttl=ATHLETE_STATS_TTL_SECONDS,
            )
    if config.bbc_team_slug:
        team_feed = BBC_TEAM_FEED_URL_TEMPLATE.format(slug=config.bbc_team_slug)
        extras["bbc_team_news"] = cache.get(
            "bbc_team_news", lambda: fetch_headlines_xml(session, team_feed)
        )
    # The months are cached for minutes; today's scoreboard, listed last so it
    # overrides them, keeps scores current while matches are on.
    for day in scoreboard_days_under_way(extras["league_months"], config.team_id, now):
        extras["league_months"].append(
            cache.get(
                f"league_day_{day}",
                lambda day=day: fetch_json(
                    session, config.scoreboard_url, params={"dates": day}
                ),
                ttl=LIVE_TTL_SECONDS,
            )
        )
    # Only the condensed report is cached: a raw summary is about 400 KB.
    for event_id, match in reported_matches(extras, config.team_id, now).items():
        live = match["state"] in ("pre", "in")  # "pre" is waiting for lineups
        settled = now - match["kickoff"] > MATCH_REPORT_SETTLES_AFTER
        extras["match_reports"][event_id] = cache.get(
            # Keyed by state so full time replaces the last live copy at once.
            f"match_report_{event_id}_{match['state']}",
            lambda event_id=event_id: match_report(
                fetch_json(
                    session,
                    # "all" finds a match in any competition.
                    SUMMARY_URL_TEMPLATE.format(league="all"),
                    params={"event": event_id},
                )
            ),
            ttl=LIVE_TTL_SECONDS if live
            else MATCH_REPORT_TTL_SECONDS if settled
            else EXTRAS_TTL_SECONDS,
        )
    for event_id in previewed_matches(extras, config.team_id, now):
        extras["head_to_head"][event_id] = cache.get(
            f"head_to_head_{event_id}",
            lambda event_id=event_id: head_to_head(
                fetch_json(
                    session,
                    SUMMARY_URL_TEMPLATE.format(league="all"),
                    params={"event": event_id},
                )
            ),
            ttl=HEAD_TO_HEAD_TTL_SECONDS,
            max_stale=3 * HEAD_TO_HEAD_TTL_SECONDS,
        )
    for match in season_matches(extras, config.team_id):
        if not match["is_team"] or not match["event_id"].isdigit():
            continue
        xg_url = MATCH_TEAM_STATS_URL_TEMPLATE.format(
            league=config.league, event_id=match["event_id"], team_id=config.team_id
        )
        settled = now - _parse_utc(match["kickoff_utc"]) > MATCH_XG_SETTLES_AFTER
        extras["match_xg"][match["event_id"]] = cache.get(
            f"match_xg_{match['event_id']}",
            lambda url=xg_url: match_expected_goals(fetch_json(session, url)),
            ttl=COMPLETED_TTL_SECONDS if settled else OTHER_TEAMS_TTL_SECONDS,
            max_stale=3 * COMPLETED_TTL_SECONDS,
        )
    return extras


# --------------------------------------------------------------------------
# Mode detection (pure, testable without hitting the network)
# --------------------------------------------------------------------------


def _safe_int(value: Any) -> Optional[int]:
    try:
        return int(float(value))
    except (TypeError, ValueError):
        return None


def _parse_utc(value: Optional[str]) -> Optional[datetime]:
    """Parse an ESPN ISO8601 timestamp; None if missing or malformed."""
    if not value:
        return None
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    return parsed if parsed.tzinfo else parsed.replace(tzinfo=timezone.utc)


def _iso_z(value: datetime) -> str:
    return (
        value.astimezone(timezone.utc)
        .isoformat(timespec="seconds")
        .replace("+00:00", "Z")
    )


def _score(competitor: Optional[dict]) -> Optional[int]:
    """The scoreboard endpoint gives scores as strings; the team schedule
    endpoint gives {"value": 2.0, ...} objects."""
    score = (competitor or {}).get("score")
    if isinstance(score, dict):
        score = score.get("value")
    return _safe_int(score)


def _team_name(competitor: Optional[dict]) -> str:
    team = (competitor or {}).get("team") or {}
    return team.get("displayName") or team.get("name") or "Unknown"


def _state(competition: dict) -> str:
    status_type = (competition.get("status") or {}).get("type") or {}
    return status_type.get("state") or "pre"


def match_events(competition: dict, team_id: str) -> list[dict]:
    """Goals and red cards, in the order ESPN lists them.

    `side` is who benefits from a goal: ESPN credits own goals to the team
    they count for, while the named player belongs to the other one.
    """
    events = []
    for detail in competition.get("details") or []:
        if detail.get("shootout"):
            continue
        if detail.get("scoringPlay"):
            if detail.get("ownGoal"):
                kind = "own_goal"
            elif detail.get("penaltyKick"):
                kind = "penalty"
            else:
                kind = "goal"
        elif detail.get("redCard"):
            kind = "red_card"
        else:
            continue
        players = detail.get("athletesInvolved") or [{}]
        event_team_id = str((detail.get("team") or {}).get("id", ""))
        events.append(
            {
                "kind": kind,
                "clock": (detail.get("clock") or {}).get("displayValue") or "",
                "player": players[0].get("displayName") or "",
                "side": "team" if event_team_id == str(team_id) else "opponent",
            }
        )
    return events


def _find_team_competitor(
    competitors: list[dict], team_id: str
) -> tuple[Optional[dict], Optional[dict]]:
    """Return (team_competitor, opponent_competitor) from a competitors list."""
    team_competitor = None
    opponent_competitor = None
    for competitor in competitors or []:
        competitor_team_id = str((competitor.get("team") or {}).get("id", ""))
        if competitor_team_id == str(team_id):
            team_competitor = competitor
        else:
            opponent_competitor = competitor
    return team_competitor, opponent_competitor


def find_team_competition(scoreboard_data: dict, team_id: str) -> Optional[dict]:
    """Find today's competition (match) dict involving team_id, if any.

    Returns the raw ESPN "competition" object (has status + competitors),
    or None if the team has no match in this scoreboard response.
    """
    if not scoreboard_data:
        return None

    for event in scoreboard_data.get("events") or []:
        for competition in event.get("competitions") or []:
            competitors = competition.get("competitors") or []
            team_competitor, _ = _find_team_competitor(competitors, team_id)
            if team_competitor is not None:
                return competition

    return None


def classify_competition(competition: dict, team_id: str) -> dict:
    """Turn a competition dict into a live/matchday mode payload.

    Assumes `competition` involves `team_id` (i.e. came from
    find_team_competition). Pure function, no network access.
    """
    competitors = competition.get("competitors") or []
    team_competitor, opponent_competitor = _find_team_competitor(
        competitors, team_id
    )

    opponent_name = (
        (opponent_competitor or {}).get("team", {}).get("displayName")
        or (opponent_competitor or {}).get("team", {}).get("name")
        or "Unknown"
    )
    home_away = (team_competitor or {}).get("homeAway", "unknown")

    status = competition.get("status") or {}
    status_type = status.get("type") or {}
    state = status_type.get("state", "pre")

    if state == "in":
        return {
            "mode": "live",
            "live": {
                "opponent": opponent_name,
                "home_away": home_away,
                "score": {
                    "team": _safe_int((team_competitor or {}).get("score")),
                    "opponent": _safe_int((opponent_competitor or {}).get("score")),
                },
                "clock": status.get("displayClock"),
                "period": status.get("period"),
                "status_detail": status_type.get("shortDetail")
                or status_type.get("detail"),
                "events": match_events(competition, team_id),
            },
        }

    # "pre" (not started) or "post" (finished) -> matchday
    matchday: dict[str, Any] = {
        "opponent": opponent_name,
        "home_away": home_away,
    }
    if state == "post":
        matchday["final_score"] = {
            "team": _safe_int((team_competitor or {}).get("score")),
            "opponent": _safe_int((opponent_competitor or {}).get("score")),
        }
        matchday["events"] = match_events(competition, team_id)
    else:
        matchday["kickoff_utc"] = competition.get("date") or ""

    return {"mode": "matchday", "matchday": matchday}


def team_matches(data: Optional[dict], team_id: str) -> list[dict]:
    """Normalize a team-schedule (or scoreboard) response to this team's
    matches, oldest first. `state` is ESPN's pre/in/post."""
    matches = []
    for event in (data or {}).get("events") or []:
        for competition in event.get("competitions") or []:
            team, opponent = _find_team_competitor(
                competition.get("competitors") or [], team_id
            )
            kickoff = event.get("date")
            if team is None or _parse_utc(kickoff) is None:
                continue
            league = event.get("league") or {}
            opponent_name = _team_name(opponent)
            matches.append(
                {
                    "event_id": str(event.get("id") or ""),
                    "opponent": opponent_name,
                    "opponent_id": str(((opponent or {}).get("team") or {}).get("id", "")),
                    "opponent_abbreviation": ((opponent or {}).get("team") or {}).get(
                        "abbreviation"
                    )
                    or opponent_name[:3].upper(),
                    "home_away": team.get("homeAway", "unknown"),
                    "kickoff_utc": kickoff,
                    "competition": league.get("shortName") or league.get("name") or "",
                    "competition_slug": league.get("slug") or "",
                    "venue": (competition.get("venue") or {}).get("fullName") or "",
                    "state": _state(competition),
                    "score": {"team": _score(team), "opponent": _score(opponent)},
                }
            )
    matches.sort(key=lambda match: _parse_utc(match["kickoff_utc"]))
    return matches


def upcoming_fixtures(
    fixtures_data: Optional[dict],
    team_id: str,
    now: datetime,
    limit: int = FIXTURES_LIMIT,
) -> list[dict]:
    """This team's not-yet-started matches, soonest first."""
    return _upcoming(team_matches(fixtures_data, team_id), now, limit)


def _upcoming(matches: list[dict], now: datetime, limit: int) -> list[dict]:
    keys = (
        "event_id", "opponent", "opponent_id", "opponent_abbreviation", "home_away",
        "kickoff_utc", "competition", "venue",
    )
    return [
        {key: match[key] for key in keys}
        for match in matches
        if match["state"] == "pre" and _parse_utc(match["kickoff_utc"]) > now
    ][:limit]


def recent_results(
    results_data: Optional[dict], team_id: str, limit: int = RESULTS_LIMIT
) -> list[dict]:
    """This team's finished matches, most recent first. Matches without a
    score (postponed, abandoned) are skipped."""
    return _finished(team_matches(results_data, team_id), limit)


def _finished(matches: list[dict], limit: int) -> list[dict]:
    keys = (
        "event_id", "opponent", "opponent_id", "opponent_abbreviation", "home_away",
        "kickoff_utc", "competition", "venue", "score",
    )
    results = [
        {key: match[key] for key in keys}
        for match in matches
        if match["state"] == "post" and None not in match["score"].values()
    ]
    return results[::-1][:limit]


def team_page_matches(
    matches: list[dict], league: list[dict], team_id: str, now: datetime,
    limit: int = TEAM_PAGE_MATCHES,
) -> dict[str, list[dict]]:
    """A club's latest results, newest first, and next fixtures, soonest
    first, in all competitions.

    `matches` is its schedule, up to an hour old. `league` is league_matches,
    which is kept current, so it supplies any league match finished since.
    """
    finished = {
        match["event_id"]: match
        for match in league
        if match["completed"] and team_id in (match["home_id"], match["away_id"])
        and None not in (match["home_score"], match["away_score"])
    }
    known = {match["event_id"] for match in matches if match["state"] == "post"}
    league_ids = {match["event_id"] for match in league}
    competition = next(
        (m["competition"] for m in matches if m["event_id"] in league_ids), ""
    )
    merged = [match for match in matches if match["event_id"] not in finished.keys() - known]
    for event_id in finished.keys() - known:
        match = finished[event_id]
        side, other = (
            ("home", "away") if team_id == match["home_id"] else ("away", "home")
        )
        merged.append(
            {
                "event_id": event_id,
                "opponent": match[other],
                "opponent_id": match[f"{other}_id"],
                "opponent_abbreviation": match[other][:3].upper(),
                "home_away": side,
                "kickoff_utc": match["kickoff_utc"],
                "competition": competition,
                "venue": "",
                "state": "post",
                "score": {"team": match[f"{side}_score"], "opponent": match[f"{other}_score"]},
            }
        )
    merged.sort(key=lambda match: _parse_utc(match["kickoff_utc"]))
    return {
        "results": _finished(merged, limit),
        "fixtures": _upcoming(merged, now, limit),
    }


def next_fixture(fixtures_data: Optional[dict], team_id: str, now: datetime) -> dict:
    """Idle mode's next_fixture payload; all-None if nothing is scheduled."""
    fixtures = upcoming_fixtures(fixtures_data, team_id, now, limit=1)
    keys = ("opponent", "kickoff_utc", "home_away")
    if not fixtures:
        return dict.fromkeys(keys)
    return {key: fixtures[0][key] for key in keys}


def current_competition_slug(
    fixtures_data: Optional[dict],
    results_data: Optional[dict],
    team_id: str,
    now: datetime,
    local_tz: Any = timezone.utc,
) -> Optional[str]:
    """ESPN slug of the competition this team is playing in today, if any.

    The configured league's scoreboard never lists cup or European matches,
    so run_once uses this to pick which scoreboard to read instead.
    """
    for data in (fixtures_data, results_data):
        for match in team_matches(data, team_id):
            kickoff = _parse_utc(match["kickoff_utc"])
            in_progress = timedelta(0) <= now - kickoff <= MATCH_WINDOW
            if not in_progress and not _is_on_date(match["kickoff_utc"], now, local_tz):
                continue
            # The slug comes from a remote payload and goes into a URL path.
            if re.fullmatch(r"[a-z0-9._-]+", match["competition_slug"]):
                return match["competition_slug"]
    return None


# --------------------------------------------------------------------------
# League matches and form
# --------------------------------------------------------------------------


def league_matches(months: list[Optional[dict]], team_id: str) -> list[dict]:
    """Every match in the given scoreboard responses, oldest first."""
    matches: dict[str, dict] = {}
    for data in months:
        for event in (data or {}).get("events") or []:
            competition = (event.get("competitions") or [{}])[0]
            sides = {
                competitor.get("homeAway"): competitor
                for competitor in competition.get("competitors") or []
            }
            if _parse_utc(event.get("date")) is None or not {"home", "away"} <= set(sides):
                continue
            state = _state(competition)
            home, away = sides["home"], sides["away"]
            ids = [str((side.get("team") or {}).get("id", "")) for side in (home, away)]
            status_type = (competition.get("status") or {}).get("type") or {}
            matches[str(event.get("id") or f"{event['date']}-{ids}")] = {
                "event_id": str(event.get("id") or ""),
                "home_id": ids[0],
                "away_id": ids[1],
                "home": _team_name(home),
                "away": _team_name(away),
                # ESPN reports "0" for matches that haven't kicked off.
                "home_score": None if state == "pre" else _score(home),
                "away_score": None if state == "pre" else _score(away),
                "kickoff_utc": event["date"],
                "state": state,
                "completed": bool(status_type.get("completed")),
                "status_detail": status_type.get("shortDetail") or "",
                "is_team": str(team_id) in ids,
            }
    return sorted(matches.values(), key=lambda match: _parse_utc(match["kickoff_utc"]))


def team_events(scoreboard_data: Optional[dict], team_id: str) -> dict:
    """A scoreboard response cut down to the team's own matches."""
    return {
        "events": [
            event
            for event in (scoreboard_data or {}).get("events") or []
            if find_team_competition({"events": [event]}, team_id)
        ]
    }


def month_matches(scoreboard_data: Optional[dict], team_id: str) -> Optional[list[dict]]:
    """The matches in a scoreboard response; None if there isn't one."""
    return None if scoreboard_data is None else league_matches([scoreboard_data], team_id)


def _completed(matches: list[dict]) -> Counter:
    return Counter(
        side
        for match in matches
        if match["completed"]
        for side in (match["home_id"], match["away_id"])
    )


def live_table(
    table: list[dict], matches: list[dict], completed_earlier: Optional[dict], now: datetime
) -> list[dict]:
    """The standings as they'd be if every match in progress ended now; []
    when there's nothing to add to the published ones.

    Rows are as in `table`, plus `change`, the places gained (negative: lost),
    and `playing`. ESPN's standings leave out a match until some time around
    its end, so each club's games played, against how many of its matches have
    started, says whether its latest is still to be added. `completed_earlier`
    is each club's completed matches from before `matches`, or None if unknown.
    """
    recent = [
        match
        for match in matches
        if (match["state"] == "in" or match["completed"])
        and None not in (match["home_score"], match["away_score"])
        and timedelta(0) <= now - _parse_utc(match["kickoff_utc"]) <= STANDINGS_LAG
    ]
    if not recent:
        return []

    completed = _completed(matches)
    rows = []
    added = False
    for row in table:
        club = row["team_id"]
        own = [match for match in recent if club in (match["home_id"], match["away_id"])]
        pending = playing = [match for match in own if match["state"] == "in"]
        if completed_earlier is not None:
            missing = (
                completed_earlier.get(club, 0) + completed[club] + len(playing)
                - (row["played"] or 0)
            )
            # Any other count means the matches and the standings don't agree
            # on something older, such as an annulled result.
            if 0 <= missing <= len(own):
                pending = own[len(own) - missing:]
        row = {**row, "playing": bool(playing)}
        for match in pending:
            added = True
            scored, conceded = match["home_score"], match["away_score"]
            if club == match["away_id"]:
                scored, conceded = conceded, scored
            points, result = (
                (3, "wins") if scored > conceded
                else (0, "losses") if scored < conceded
                else (1, "draws")
            )
            for key, more in (
                ("played", 1), (result, 1), ("points", points), ("goals_for", scored),
                ("goals_against", conceded), ("goal_difference", scored - conceded),
            ):
                row[key] = (row[key] or 0) + more
        rows.append(row)
    if not added:
        return []

    def rank(row: dict) -> tuple:
        return tuple(-(row[key] or 0) for key in ("points", "goal_difference", "goals_for"))

    # Leagues that separate level teams some other way, such as head-to-head,
    # show it in their standings; there, level teams keep their current order.
    by_goals = [rank(row) for row in table] == sorted(rank(row) for row in table)
    rows.sort(key=lambda row: (rank(row) if by_goals else rank(row)[:1], row["position"]))
    return [
        # What a place earns stays with the place.
        {**row, "position": place["position"], "zone": place["zone"],
         "change": row["position"] - place["position"]}
        for row, place in zip(rows, table)
    ]


def form_by_team_id(matches: list[dict], length: int = FORM_LENGTH) -> dict[str, str]:
    """Last `length` league results per team id, oldest to newest ("WWDLW")."""
    form: dict[str, str] = {}
    for match in matches:
        home, away = match["home_score"], match["away_score"]
        if not match["completed"] or home is None or away is None:
            continue
        home_result = "W" if home > away else "L" if home < away else "D"
        away_result = {"W": "L", "L": "W", "D": "D"}[home_result]
        form[match["home_id"]] = form.get(match["home_id"], "") + home_result
        form[match["away_id"]] = form.get(match["away_id"], "") + away_result
    return {team: results[-length:] for team, results in form.items()}


def season_matches(extras: dict, team_id: str) -> list[dict]:
    """The season's finished league matches, oldest first; [] if the earlier
    ones are unknown."""
    if extras.get("earlier_matches") is None:
        return []
    recent = league_matches(extras.get("league_months") or [], team_id)
    matches = {match["event_id"]: match for match in extras["earlier_matches"] + recent}
    return sorted(
        (
            match
            for match in matches.values()
            if match["completed"] and None not in (match["home_score"], match["away_score"])
        ),
        key=lambda match: _parse_utc(match["kickoff_utc"]),
    )


def match_expected_goals(data: Optional[dict]) -> Optional[dict]:
    """A club's expected goals for and against in one match, each None if
    ESPN doesn't have it (yet); None if the fetch failed."""
    if data is None:
        return None
    stats = season_values(data)
    return {"for": stats.get("expectedGoals"), "against": stats.get("expectedGoalsConceded")}


def club_trends(
    table: list[dict], matches: list[dict], team_id: str, match_xg: dict[str, Optional[dict]]
) -> dict[str, dict]:
    """How each club's season has gone: lists with an entry per league match
    it has finished, oldest first.

    `positions` is its place at the end of the day of the match, and `points`,
    `goals_for` and `goals_against` its totals after it. They're worked out
    from results, so any points deduction is missing, and clubs level on goals
    scored too are in alphabetical order. The configured team also has
    `expected_goals` and `expected_against` for each match, null if unknown.
    """
    totals = {
        row["team_id"]: {"points": 0, "goals_for": 0, "goals_against": 0, "name": row["team"]}
        for row in table
    }
    trends: dict[str, dict] = {
        club: {"positions": [], "points": [], "goals_for": [], "goals_against": []}
        for club in totals
    }
    days: dict[Any, list[dict]] = {}
    for match in matches:
        if match["home_id"] in totals and match["away_id"] in totals:
            day = _parse_utc(match["kickoff_utc"]).astimezone(SCOREBOARD_TZ).date()
            days.setdefault(day, []).append(match)

    for day in sorted(days):
        played = []
        for match in days[day]:
            for side, other in (("home", "away"), ("away", "home")):
                club = match[f"{side}_id"]
                scored, conceded = match[f"{side}_score"], match[f"{other}_score"]
                total = totals[club]
                total["points"] += 3 if scored > conceded else scored == conceded
                total["goals_for"] += scored
                total["goals_against"] += conceded
                for key in ("points", "goals_for", "goals_against"):
                    trends[club][key].append(total[key])
                played.append(club)
                if club == str(team_id):
                    xg = match_xg.get(match["event_id"]) or {}
                    trends[club].setdefault("expected_goals", []).append(xg.get("for"))
                    trends[club].setdefault("expected_against", []).append(xg.get("against"))
        order = sorted(
            totals,
            key=lambda club: (
                -totals[club]["points"],
                totals[club]["goals_against"] - totals[club]["goals_for"],
                -totals[club]["goals_for"],
                totals[club]["name"],
            ),
        )
        for club in played:
            trends[club]["positions"].append(order.index(club) + 1)
    return {club: trend for club, trend in trends.items() if trend["points"]}


def league_scores(matches: list[dict], now: datetime) -> list[dict]:
    """The recent/upcoming slice of league_matches, for display."""
    earliest = now - timedelta(days=LEAGUE_SCORES_PAST_DAYS)
    latest = now + timedelta(days=LEAGUE_SCORES_FUTURE_DAYS)
    keys = (
        "event_id", "home", "away", "home_id", "away_id", "home_score", "away_score",
        "kickoff_utc", "state", "status_detail", "is_team",
    )
    return [
        {key: match[key] for key in keys}
        for match in matches
        if earliest <= _parse_utc(match["kickoff_utc"]) <= latest
    ]


def _standings_entries(standings_data: Optional[dict]) -> list[dict]:
    """Flatten every group's entries from a standings response.

    ESPN nests the actual rows under children[].standings.entries. In
    practice a single-league standings response (like eng.1) has exactly one
    child/group; this doesn't attempt to handle multi-group standings (e.g.
    conference splits) correctly beyond concatenating them. Defensive about
    unexpected shapes (non-dict/non-list) since there's no official schema.
    """
    if not isinstance(standings_data, dict):
        return []

    children = standings_data.get("children")
    if not isinstance(children, list):
        return []

    entries: list[dict] = []
    for child in children:
        if not isinstance(child, dict):
            continue
        standings = child.get("standings")
        if not isinstance(standings, dict):
            continue
        child_entries = standings.get("entries")
        if isinstance(child_entries, list):
            entries.extend(entry for entry in child_entries if isinstance(entry, dict))
    return entries


def _row_from_entry(
    entry: dict, index: int, team_id: str, form: Optional[dict[str, str]] = None
) -> dict:
    """Shared by table_slice_from_standings and full_table_from_standings -
    the only difference between them is which entries they pass in here."""
    team = entry.get("team") or {}
    stats = {stat.get("name"): stat.get("value") for stat in entry.get("stats") or []}
    display_name = team.get("displayName") or team.get("name") or "Unknown"
    return {
        "team": display_name,
        # ESPN's short code (e.g. "LIV"), when present - a compact,
        # disambiguated alternative to "team" for space-constrained display
        # (unlike a naive truncation of "team", which risks collisions:
        # "Manchester City"/"Manchester United" would both truncate to
        # "Manc"). Falls back to a truncated name rather than omitting the
        # field, so consumers don't need a second fallback path of their own.
        "abbreviation": team.get("abbreviation") or display_name[:3].upper(),
        "position": _safe_int(stats.get("rank")) or (index + 1),
        "played": _safe_int(stats.get("gamesPlayed")),
        "wins": _safe_int(stats.get("wins")),
        "draws": _safe_int(stats.get("ties")),
        "losses": _safe_int(stats.get("losses")),
        "goals_for": _safe_int(stats.get("pointsFor")),
        "goals_against": _safe_int(stats.get("pointsAgainst")),
        "points": _safe_int(stats.get("points")),
        "goal_difference": _safe_int(stats.get("pointDifferential")),
        # What this position currently earns, e.g. "Champions League" or
        # "Relegation"; "" for mid-table.
        "zone": (entry.get("note") or {}).get("description") or "",
        "form": (form or {}).get(str(team.get("id") or ""), ""),
        "team_id": str(team.get("id") or ""),
        "is_team": str((team.get("id") or "")) == str(team_id),
    }


def standings_team_ids(standings_data: Optional[dict]) -> list[str]:
    """ESPN ids of every team in the standings, in table order."""
    ids = []
    for entry in _standings_entries(standings_data):
        team_id = str((entry.get("team") or {}).get("id", ""))
        if team_id.isdigit() and team_id not in ids:
            ids.append(team_id)
    return ids


def team_pages(
    table: list[dict], team_stats: dict, team_rosters: dict, own_id: str,
    own_players: list[dict], matches: Optional[dict] = None,
) -> tuple[dict, list[dict]]:
    """Every club's season stats and squad, keyed by team id, plus the league
    averages of the season stats. The configured team's squad comes in
    already built (with minutes); other squads have none. `matches` is
    team_page_matches by team id."""
    teams: dict[str, dict] = {}
    values = []
    played = []
    for row in table:
        team_id = row.get("team_id")
        if not team_id:
            continue
        stats = season_values((team_stats or {}).get(team_id))
        covered = matches_covered(stats, row.get("played"))
        if stats:
            values.append(stats)
            played.append(covered)
        teams[team_id] = {
            "name": row["team"],
            "abbreviation": row["abbreviation"],
            "season_stats": season_stat_groups(None, covered, stats),
            "stats_played": covered if stats else None,
            "players": own_players if team_id == str(own_id)
            else players_from_roster((team_rosters or {}).get(team_id)),
            **((matches or {}).get(team_id) or {"results": [], "fixtures": []}),
        }
    averages = []
    if values:
        averages = season_stat_groups(
            None, sum(played) / len(played), league_average_values(values)
        )
    return teams, averages


def table_slice_from_standings(
    standings_data: Optional[dict],
    team_id: str,
    context: int = TABLE_CONTEXT_SIZE,
) -> list[dict]:
    """Return the configured team's standings row plus `context` rows of
    surrounding table either side, sorted by position.

    Returns [] if the team isn't found in the standings (newly promoted and
    not yet listed, unexpected response shape, etc.) rather than raising.
    Pure function, no network access. See full_table_from_standings for the
    unwindowed equivalent.
    """
    entries = _standings_entries(standings_data)

    team_index = None
    for index, entry in enumerate(entries):
        if str((entry.get("team") or {}).get("id", "")) == str(team_id):
            team_index = index
            break

    if team_index is None:
        return []

    start = max(0, team_index - context)
    end = min(len(entries), team_index + context + 1)

    return [
        _row_from_entry(entry, index, team_id)
        for index, entry in enumerate(entries[start:end], start=start)
    ]


def full_table_from_standings(
    standings_data: Optional[dict],
    team_id: str,
    form: Optional[dict[str, str]] = None,
) -> list[dict]:
    """Return every team's standings row, sorted by position - no windowing.

    Same row shape and defensive handling as table_slice_from_standings
    (returns [] rather than raising on missing/malformed data), just without
    the ±context slicing - for a display that scrolls through the whole
    table rather than showing a fixed-size neighborhood around the
    configured team. Pure function, no network access.
    """
    entries = _standings_entries(standings_data)
    return [
        _row_from_entry(entry, index, team_id, form)
        for index, entry in enumerate(entries)
    ]


def headlines_from_rss(
    xml_text: Optional[str],
    team_display_name: Optional[str] = None,
    limit: int = HEADLINES_LIMIT,
) -> list[str]:
    """Extract up to `limit` headline titles from a BBC Sport RSS feed body.

    When `team_display_name` is given, headlines mentioning it (case
    insensitive) are surfaced first, then general headlines fill any
    remaining slots — general headlines are never dropped just because
    there aren't enough team-specific ones. Pure function: takes the
    already-fetched XML text, does no network access, and returns []
    rather than raising on empty/malformed XML.
    """
    if not xml_text:
        return []

    try:
        root = ET.fromstring(xml_text)
    except ET.ParseError:
        log.error("could not parse RSS feed XML")
        return []

    titles = []
    for item in root.findall("./channel/item"):
        title = (item.findtext("title") or "").strip()
        if title:
            titles.append(title)

    if not team_display_name:
        return titles[:limit]

    needle = team_display_name.lower()
    team_titles = [title for title in titles if needle in title.lower()]
    other_titles = [title for title in titles if needle not in title.lower()]
    return (team_titles + other_titles)[:limit]


# --------------------------------------------------------------------------
# Statistics
# --------------------------------------------------------------------------


def season_of(standings_data: Optional[dict]) -> Optional[dict]:
    """The season year and type ids the standings are for, as
    SEASON_STATS_URL_TEMPLATE needs them; None if they're missing."""
    entries = (standings_data or {}).get("children") or [{}]
    standings = (entries[0] if isinstance(entries[0], dict) else {}).get("standings")
    year = _safe_int(((standings_data or {}).get("season") or {}).get("year"))
    season_type = _safe_int((standings or {}).get("seasonType"))
    if year is None or season_type is None:
        return None
    return {"year": year, "season_type": season_type}


def _stat_values(categories: Any) -> dict[str, float]:
    """Flatten ESPN's categories[].stats[] into {name: value}."""
    values: dict[str, float] = {}
    for category in categories if isinstance(categories, list) else []:
        for stat in (category or {}).get("stats") or []:
            try:
                values[stat["name"]] = float(stat.get("value", stat.get("displayValue")))
            except (KeyError, TypeError, ValueError):
                continue
    return values


def _flat_stat_values(stats: Any) -> dict[str, float]:
    """{name: value} from a flat [{"name", "displayValue"}] list, the shape
    match statistics come in."""
    return _stat_values([{"stats": stats}])


def _count(value: float) -> str:
    return str(int(round(value)))


def _percent(part: float, whole: float) -> str:
    return f"{100 * part / whole:.0f}%" if whole else ""


def season_values(season_data: Optional[dict]) -> dict[str, float]:
    """A team's raw season stats, {name: value}."""
    return _stat_values(((season_data or {}).get("splits") or {}).get("categories"))


def matches_covered(stats: dict[str, float], played: Optional[int]) -> int:
    """How many matches a team's raw season stats cover. ESPN adds a match to
    them many hours after adding it to the standings, so `played` from the
    standings is only a fallback."""
    return int(stats.get("appearances") or played or 0)


def league_average_values(teams: list[dict[str, float]]) -> dict[str, float]:
    """The mean of each stat over the teams that report it."""
    totals: dict[str, list[float]] = {}
    for stats in teams:
        for name, value in stats.items():
            totals.setdefault(name, []).append(value)
    return {name: sum(values) / len(values) for name, values in totals.items()}


def season_stat_groups(
    season_data: Optional[dict], played: float, stats: Optional[dict[str, float]] = None
) -> list[dict]:
    """The team's season numbers, grouped for display.

    Some of ESPN's derived figures are wrong (savePct comes back as .007,
    draws as 0), so percentages are computed here from the underlying counts,
    and only counts and per-game averages are taken as given. Pass `stats`
    instead of `season_data` for already-flattened values (league averages).

    Each row also carries `number`, a per-game or percentage figure that's
    comparable between teams, and `better`: "high", "low", or null when
    neither is clearly better.
    """
    if stats is None:
        stats = season_values(season_data)
    if not stats:
        return []

    # Each helper returns (value, per_game, number) or None when missing.
    def count(name: str) -> Optional[tuple[str, str, float]]:
        if name not in stats:
            return None
        value = stats[name]
        if not played:
            return _count(value), "", value
        return _count(value), f"{value / played:.1f}", value / played

    def average(name: str) -> Optional[tuple[str, str, float]]:
        # ESPN gives expected goals only as a per-game average.
        if name not in stats:
            return None
        return f"{stats[name] * played:.1f}", f"{stats[name]:.2f}", stats[name]

    def ratio(part: str, whole: str, as_percent: bool = False) -> Optional[tuple[str, str, float]]:
        if part not in stats or whole not in stats or not stats[whole]:
            return None
        rate = 100 * stats[part] / stats[whole]
        if as_percent:
            return f"{rate:.0f}%", "", rate
        return f"{_count(stats[part])}/{_count(stats[whole])}", "", rate

    def difference(plus: str, minus: str) -> Optional[tuple[str, str, float]]:
        if plus not in stats or minus not in stats:
            return None
        value = stats[plus] - stats[minus]
        if not played:
            return f"{value:+.0f}", "", value
        return f"{value:+.0f}", f"{value / played:+.1f}", value / played

    def possession() -> Optional[tuple[str, str, float]]:
        if "possessionPct" not in stats:
            return None
        return f"{stats['possessionPct']:.1f}%", "", stats["possessionPct"]

    high, low, neither = "high", "low", None
    groups = [
        ("Attack", [
            ("Goals", count("totalGoals"), high),
            ("Expected goals", average("avgExpectedGoals"), high),
            ("Shots", count("totalShots"), high),
            ("Shots on target", count("shotsOnTarget"), high),
            ("Shot accuracy", ratio("shotsOnTarget", "totalShots", as_percent=True), high),
            ("Big chances created", count("bigChanceCreated"), high),
            ("Penalties scored", ratio("penaltyKickGoals", "penaltyKickShots"), high),
            ("Corners won", count("wonCorners"), high),
        ]),
        ("Possession", [
            ("Possession", possession(), high),
            ("Passes", count("totalPasses"), high),
            ("Pass accuracy", ratio("accuratePasses", "totalPasses", as_percent=True), high),
            ("Crosses completed", ratio("accurateCrosses", "totalCrosses"), high),
            ("Long balls completed", ratio("accurateLongBalls", "totalLongBalls"), high),
        ]),
        ("Defence", [
            ("Goals conceded", count("goalsConceded"), low),
            ("Expected goals against", average("avgExpectedGoalsConceded"), low),
            ("Clean sheets", count("cleanSheet"), high),
            ("Shots faced", count("shotsFaced"), low),
            ("Saves", count("saves"), neither),
            ("Tackles won", ratio("effectiveTackles", "totalTackles"), high),
            ("Interceptions", count("interceptions"), neither),
            ("Clearances", count("totalClearance"), neither),
        ]),
        ("Discipline", [
            ("Yellow cards", count("yellowCards"), low),
            ("Red cards", count("redCards"), low),
            ("Fouls committed", count("foulsCommitted"), low),
            ("Fouls won", count("foulsSuffered"), high),
            ("Foul differential", difference("foulsSuffered", "foulsCommitted"), high),
            ("Offsides", count("offsides"), low),
        ]),
    ]
    result = []
    for title, rows in groups:
        stats_rows = [
            {
                "label": label,
                "value": value[0],
                "per_game": value[1],
                "number": round(value[2], 3),
                "better": better,
            }
            for label, value, better in rows
            if value is not None
        ]
        if stats_rows:
            result.append({"title": title, "stats": stats_rows})
    return result


def _roster_appearances(athlete: Any) -> tuple[dict[str, float], int]:
    splits = ((athlete or {}).get("statistics") or {}).get("splits") or {}
    stats = _stat_values(splits.get("categories"))
    return stats, int(stats.get("appearances", 0))


def played_athlete_ids(roster_data: Optional[dict]) -> list[str]:
    """ESPN ids of the squad members who have played this season."""
    ids = []
    for athlete in (roster_data or {}).get("athletes") or []:
        athlete_id = str((athlete or {}).get("id", ""))
        if athlete_id.isdigit() and _roster_appearances(athlete)[1]:
            ids.append(athlete_id)
    return ids


def _minutes(athlete_data: Optional[dict]) -> Optional[int]:
    stats = _stat_values(((athlete_data or {}).get("splits") or {}).get("categories"))
    return int(stats["minutes"]) if "minutes" in stats else None


def players_from_roster(
    roster_data: Optional[dict], athlete_stats: Optional[dict] = None
) -> list[dict]:
    """League stats for every squad member who has played, most appearances
    first. The roster lists unused players without any statistics. Minutes
    come from the separate per-player stats, keyed by athlete id; a player
    whose stats couldn't be fetched gets null minutes."""
    players = []
    for athlete in (roster_data or {}).get("athletes") or []:
        stats, appearances = _roster_appearances(athlete)
        if not appearances:
            continue
        players.append(
            {
                "id": str(athlete.get("id", "")),
                "name": _clean(athlete.get("displayName")) or "Unknown",
                "jersey": _clean(athlete.get("jersey")),
                # G, D, M or F
                "position": _clean((athlete.get("position") or {}).get("abbreviation")),
                "appearances": appearances,
                "starts": appearances - int(stats.get("subIns", 0)),
                "minutes": _minutes(
                    (athlete_stats or {}).get(str(athlete.get("id", "")))
                ),
                "goals": int(stats.get("totalGoals", 0)),
                "assists": int(stats.get("goalAssists", 0)),
                "shots": int(stats.get("totalShots", 0)),
                "shots_on_target": int(stats.get("shotsOnTarget", 0)),
                "yellow_cards": int(stats.get("yellowCards", 0)),
                "red_cards": int(stats.get("redCards", 0)),
                "saves": int(stats.get("saves", 0)),
            }
        )
    players.sort(key=lambda player: (-player["appearances"], player["name"]))
    return players


# (title, [(label, stat, total or None)]); see player_stat_groups.
PLAYER_STAT_GROUPS = [
    ("Goalkeeping", [
        ("Saves", "saves", None),
        ("Goals conceded", "goalsConceded", None),
        ("Clean sheets", "cleanSheet", None),
        ("Penalties saved", "penaltyKicksSaved", "penaltyKicksFaced"),
        ("Crosses caught", "crossesCaught", None),
        ("Punches", "punches", None),
    ]),
    ("Attack", [
        ("Goals", "totalGoals", None),
        ("Shots", "totalShots", None),
        ("Shots on target", "shotsOnTarget", None),
        ("Hit the woodwork", "shotsOnPost", None),
        ("Big chances missed", "bigChanceMissed", None),
        ("Penalties scored", "penaltyKickGoals", "penaltyKickShots"),
        ("Touches in the box", "touchesInOppBox", None),
        ("Offsides", "offsides", None),
    ]),
    ("Passing", [
        ("Assists", "goalAssists", None),
        ("Chances created", "shotAssists", None),
        ("Big chances created", "bigChanceCreated", None),
        ("Passes completed", "accuratePasses", "totalPasses"),
        ("Crosses completed", "accurateCrosses", "totalCrosses"),
        ("Long balls completed", "accurateLongBalls", "totalLongBalls"),
        ("Progressive carries", "progressiveCarries", None),
    ]),
    ("Defence and discipline", [
        ("Tackles won", "effectiveTackles", "totalTackles"),
        ("Duels won", "duelsWon", "duels"),
        ("Interceptions", "interceptions", None),
        ("Clearances", "totalClearance", None),
        ("Recoveries", "recoveries", None),
        ("Fouls committed", "foulsCommitted", None),
        ("Fouls won", "foulsSuffered", None),
    ]),
]


def player_stat_groups(athlete_data: Optional[dict], goalkeeper: bool) -> list[dict]:
    """A player's league season in more detail than the squad list. `rate` is
    per 90 minutes, or the success rate of a completed/attempted figure."""
    stats = season_values(athlete_data)
    minutes = stats.get("minutes") or 0
    groups = []
    for title, rows in PLAYER_STAT_GROUPS:
        if title == "Goalkeeping" and not goalkeeper:
            continue
        shown = []
        for label, key, total in rows:
            if key not in stats or (total and not stats.get(total)):
                continue  # including no penalties taken, say
            if total:
                value = f"{_count(stats[key])}/{_count(stats[total])}"
                rate = _percent(stats[key], stats[total])
            else:
                value = _count(stats[key])
                rate = f"{90 * stats[key] / minutes:.2f}" if minutes else ""
            shown.append({"label": label, "value": value, "rate": rate})
        if shown:
            groups.append({"title": title, "stats": shown})
    return groups


# Our names for the statistics in a player's overview.
PLAYER_LOG_STATS = {
    "starts": "starts", "totalGoals": "goals", "goalAssists": "assists",
    "totalShots": "shots", "shotsOnTarget": "shots_on_target",
    "yellowCards": "yellow_cards", "redCards": "red_cards",
    "cleanSheet": "clean_sheets", "saves": "saves", "goalsConceded": "goals_conceded",
}


def player_overview(data: Optional[dict]) -> Optional[dict]:
    """A player's season by competition, including for their country, and
    latest matches, newest first; None if the fetch failed."""
    if data is None:
        return None

    def named(names: Any, values: Any) -> dict[str, int]:
        return {
            PLAYER_LOG_STATS[name]: _safe_int(value) or 0
            for name, value in zip(names or [], values or [])
            if name in PLAYER_LOG_STATS
        }

    statistics = data.get("statistics") or {}
    competitions = [
        {
            "name": _clean(split.get("displayName")),
            **named(statistics.get("names"), split.get("stats")),
        }
        for split in statistics.get("splits") or []
    ]

    log_data = data.get("gameLog") or {}
    events = log_data.get("events") or {}
    if isinstance(events, list):
        events = {str(event.get("id", "")): event for event in events}
    matches = []
    for table in log_data.get("statistics") or []:
        for entry in table.get("events") or []:
            event = events.get(str(entry.get("eventId", ""))) or {}
            if _parse_utc(event.get("gameDate")) is None:
                continue
            at_home = str((event.get("team") or {}).get("id", "")) == str(
                event.get("homeTeamId", "")
            )
            home, away = _safe_int(event.get("homeTeamScore")), _safe_int(event.get("awayTeamScore"))
            stats = dict(zip(table.get("names") or [], entry.get("stats") or []))
            matches.append(
                {
                    "event_id": str(event.get("id") or ""),
                    "kickoff_utc": _iso_z(_parse_utc(event["gameDate"])),
                    "competition": event.get("leagueShortName") or event.get("leagueName") or "",
                    "opponent": _clean((event.get("opponent") or {}).get("displayName")),
                    "home_away": "home" if at_home else "away",
                    "score": {"team": home if at_home else away,
                              "opponent": away if at_home else home},
                    # "Started" or "Sub"; anything else means they didn't play.
                    "role": str(stats.get("appearances") or ""),
                    **named(table.get("names"), entry.get("stats")),
                }
            )
    matches.sort(key=lambda match: _parse_utc(match["kickoff_utc"]), reverse=True)
    return {"competitions": competitions, "matches": matches}


def player_pages(players: list[dict], athlete_stats: dict, overviews: dict) -> dict[str, dict]:
    """What there is to say about each of the team's players beyond the squad
    list, by player id."""
    pages = {}
    for player in players:
        page = {
            "stats": player_stat_groups(
                athlete_stats.get(player["id"]), player["position"] == "G"
            ),
            **(overviews.get(player["id"]) or {"competitions": [], "matches": []}),
        }
        if any(page.values()):
            pages[player["id"]] = page
    return pages


def league_leaders(
    leaders_data: Optional[dict], team_id: str, limit: int = LEADERS_LIMIT
) -> dict:
    """The league's top scorers and assisters."""
    wanted = {"goalsLeaders": "goals", "assistsLeaders": "assists"}
    result: dict[str, list] = {"goals": [], "assists": []}
    for category in (leaders_data or {}).get("stats") or []:
        key = wanted.get((category or {}).get("name"))
        if not key:
            continue
        for leader in (category.get("leaders") or [])[:limit]:
            athlete = leader.get("athlete") or {}
            team = athlete.get("team") or {}
            value = _safe_int(leader.get("value"))
            if value is None:
                continue
            matches = re.search(r"Matches: (\d+)", leader.get("displayValue") or "")
            result[key].append(
                {
                    "player": _clean(athlete.get("displayName")) or "Unknown",
                    "team": _clean(team.get("displayName")),
                    "value": value,
                    "matches": int(matches.group(1)) if matches else None,
                    "is_team": str(team.get("id", "")) == str(team_id),
                }
            )
    return result


# (key, label, how to show it); see match_stats.
MATCH_STAT_ROWS = [
    ("possessionPct", "Possession", "percent"),
    ("totalShots", "Shots", "count"),
    ("shotsOnTarget", "On target", "count"),
    ("wonCorners", "Corners", "count"),
    ("passAccuracy", "Pass accuracy", "computed"),
    ("saves", "Saves", "count"),
    ("foulsCommitted", "Fouls", "count"),
    ("offsides", "Offsides", "count"),
    ("yellowCards", "Yellow cards", "count"),
    ("redCards", "Red cards", "count"),
]


def match_stats(
    competition: dict, summary_data: Optional[dict], team_id: str
) -> list[dict]:
    """Both teams' statistics for one match, as label/team/opponent rows.

    Prefers the match summary's boxscore, which has the full set; falls back
    to the few statistics the scoreboard itself carries.
    """
    by_team: dict[str, dict[str, float]] = {}
    for entry in ((summary_data or {}).get("boxscore") or {}).get("teams") or []:
        team = str(((entry or {}).get("team") or {}).get("id", ""))
        by_team[team] = _flat_stat_values(entry.get("statistics"))
    if len(by_team) != 2 or str(team_id) not in by_team:
        by_team = {
            str((competitor.get("team") or {}).get("id", "")): _flat_stat_values(
                competitor.get("statistics")
            )
            for competitor in competition.get("competitors") or []
        }
    team_stats = by_team.pop(str(team_id), {})
    opponent_stats = next(iter(by_team.values()), {})

    def shown(stats: dict[str, float], key: str, how: str) -> Optional[str]:
        if how == "computed":
            if not stats.get("totalPasses"):
                return None
            return _percent(stats.get("accuratePasses", 0), stats["totalPasses"])
        if key not in stats:
            return None
        return f"{stats[key]:.0f}%" if how == "percent" else _count(stats[key])

    rows = []
    for key, label, how in MATCH_STAT_ROWS:
        team_value = shown(team_stats, key, how)
        opponent_value = shown(opponent_stats, key, how)
        if team_value is not None and opponent_value is not None:
            rows.append({"label": label, "team": team_value, "opponent": opponent_value})
    return rows


def scoreboard_days_under_way(
    months: list[Optional[dict]], team_id: str, now: datetime
) -> list[str]:
    """The YYYYMMDD scoreboard days of league matches that are on, or due to
    have kicked off, according to possibly outdated months."""
    return sorted(
        {
            f"{_parse_utc(match['kickoff_utc']).astimezone(SCOREBOARD_TZ):%Y%m%d}"
            for match in league_matches(months, team_id)
            if match["state"] != "post"
            and timedelta(0) <= now - _parse_utc(match["kickoff_utc"]) <= MATCH_WINDOW
        }
    )


def reported_matches(extras: dict, team_id: str, now: datetime) -> dict[str, dict]:
    """State and kickoff, by event id, of every match the document has a
    report for: the league's recent scores, including matches in progress, the
    team's results in all competitions, and matches about to start, for their
    lineups."""
    def lineups_due(match: dict) -> bool:
        until = _parse_utc(match["kickoff_utc"]) - now
        return -KICKOFF_GRACE <= until <= LINEUP_WINDOW

    upcoming = [
        {**match, "state": "pre"}
        for match in upcoming_fixtures(extras.get("fixtures"), team_id, now)
        if lineups_due(match)
    ]
    results = [
        {**match, "state": "post"} for match in recent_results(extras.get("results"), team_id)
    ]
    recent = [
        match
        for match in league_scores(
            league_matches(extras.get("league_months") or [], team_id), now
        )
        if (match["state"] in ("in", "post") and match["home_score"] is not None)
        or (match["state"] == "pre" and lineups_due(match))
    ]
    return {
        match["event_id"]: {
            "state": match["state"],
            "kickoff": _parse_utc(match["kickoff_utc"]),
        }
        for match in upcoming + results + recent
        if match["event_id"].isdigit()
    }


def previewed_matches(extras: dict, team_id: str, now: datetime) -> list[str]:
    """Event ids of the upcoming matches the document lists: the team's
    fixtures and the league's."""
    upcoming = upcoming_fixtures(extras.get("fixtures"), team_id, now) + [
        match
        for match in league_scores(
            league_matches(extras.get("league_months") or [], team_id), now
        )
        if match["state"] == "pre"
    ]
    return sorted({match["event_id"] for match in upcoming if match["event_id"].isdigit()})


def head_to_head(summary: Optional[dict]) -> Optional[list[dict]]:
    """The two clubs' last few meetings, newest first, from the summary of an
    upcoming match; None if the fetch failed."""
    if summary is None:
        return None
    meetings = []
    for series in summary.get("seasonseries") or []:
        if series.get("type") != "head-to-head":
            continue
        for event in series.get("events") or []:
            sides = {side.get("homeAway"): side for side in event.get("competitors") or []}
            home, away = sides.get("home"), sides.get("away")
            if event.get("status") != "post" or _parse_utc(event.get("date")) is None:
                continue
            if None in (_score(home), _score(away)):
                continue
            meetings.append(
                {
                    "kickoff_utc": event["date"],
                    "competition": event.get("competitionName") or "",
                    "home": _team_name(home),
                    "away": _team_name(away),
                    "home_score": _score(home),
                    "away_score": _score(away),
                }
            )
    meetings.sort(key=lambda match: _parse_utc(match["kickoff_utc"]), reverse=True)
    return meetings


# (label, how, stat, total, which way is better); see report_stats.
REPORT_STAT_ROWS = [
    ("Possession", "percent", "possessionPct", None, "high"),
    ("Shots", "count", "totalShots", None, "high"),
    ("Shots on target", "count", "shotsOnTarget", None, "high"),
    ("Blocked shots", "count", "blockedShots", None, None),
    ("Corners", "count", "wonCorners", None, "high"),
    ("Penalties scored", "ratio", "penaltyKickGoals", "penaltyKickShots", None),
    ("Passes completed", "ratio", "accuratePasses", "totalPasses", "high"),
    ("Crosses completed", "ratio", "accurateCrosses", "totalCrosses", "high"),
    ("Long balls completed", "ratio", "accurateLongBalls", "totalLongBalls", "high"),
    ("Tackles won", "ratio", "effectiveTackles", "totalTackles", "high"),
    ("Interceptions", "count", "interceptions", None, None),
    ("Clearances", "count", "totalClearance", None, None),
    ("Saves", "count", "saves", None, None),
    ("Fouls committed", "count", "foulsCommitted", None, "low"),
    ("Yellow cards", "count", "yellowCards", None, "low"),
    ("Red cards", "count", "redCards", None, "low"),
    ("Offsides", "count", "offsides", None, "low"),
]


def report_stats(home: dict[str, float], away: dict[str, float]) -> list[dict]:
    """Label/home/away rows for one match; `ahead` is the side with the
    better figure, or "" when level or neither is clearly better. Ratios
    compare by success rate."""
    rows = []
    for label, how, key, total, better in REPORT_STAT_ROWS:
        needed = {key, total} - {None}
        if not needed <= set(home) or not needed <= set(away):
            continue
        if how == "ratio" and not home[total] and not away[total]:
            continue  # e.g. no penalties
        shown, numbers = [], []
        for stats in (home, away):
            if how == "ratio":
                text = f"{_count(stats[key])}/{_count(stats[total])}"
                if stats[total]:
                    text += f" ({_percent(stats[key], stats[total])})"
                shown.append(text)
                numbers.append(stats[key] / stats[total] if stats[total] else None)
            else:
                shown.append(
                    f"{stats[key]:.0f}%" if how == "percent" else _count(stats[key])
                )
                numbers.append(stats[key])
        ahead = ""
        if better and None not in numbers and numbers[0] != numbers[1]:
            ahead = "home" if (numbers[0] > numbers[1]) == (better == "high") else "away"
        rows.append({"label": label, "home": shown[0], "away": shown[1], "ahead": ahead})
    return rows


def report_events(key_events: Any, sides: dict[str, str]) -> list[dict]:
    """The match's log: goals with the score after each, cards, missed
    penalties, substitutions and half-time. `sides` maps team id to "home" or
    "away". A goal's side is who it counts for, as in match_events."""
    events = []
    score = {"home": 0, "away": 0}
    for event in key_events or []:
        slug = str((event.get("type") or {}).get("type") or "")
        side = sides.get(str((event.get("team") or {}).get("id", "")), "")
        if event.get("shootout"):
            continue
        if event.get("scoringPlay"):
            kind = {"own-goal": "own_goal", "penalty---scored": "penalty"}.get(slug, "goal")
            if side:
                score[side] += 1
        elif slug.startswith("penalty---"):
            kind = "penalty_saved" if slug.endswith("saved") else "penalty_missed"
        elif slug in ("yellow-card", "red-card", "substitution"):
            kind = slug.replace("-", "_")
        elif slug == "halftime":
            kind = "half_time"
        else:
            continue
        # Scorer then assist, or the player coming on then the one going off.
        names = [
            ((person or {}).get("athlete") or {}).get("displayName") or ""
            for person in event.get("participants") or []
        ] + ["", ""]
        events.append(
            {
                "kind": kind,
                "clock": (event.get("clock") or {}).get("displayValue") or "",
                "side": side,
                "player": names[0],
                "other_player": names[1],
                "home_score": score["home"],
                "away_score": score["away"],
            }
        )
    return events


def logged_penalties(stats: dict[str, float], events: list[dict], side: str) -> dict[str, float]:
    """A side's match statistics with penalties counted from the match log:
    ESPN's penaltyKickGoals for a single match is always 0, scored or not.
    Without them if the log hasn't caught up with the penalties taken."""
    kinds = [event["kind"] for event in events if event["side"] == side]
    scored = kinds.count("penalty")
    taken = scored + kinds.count("penalty_saved") + kinds.count("penalty_missed")
    stats = dict(stats)
    espn_taken = stats.pop("penaltyKickShots", None)
    stats.pop("penaltyKickGoals", None)
    if espn_taken is not None and taken >= espn_taken:
        stats.update(penaltyKickGoals=scored, penaltyKickShots=taken)
    return stats


def match_lineups(rosters: Any) -> Optional[dict]:
    """Each side's formation, starting eleven and bench; None until a lineup
    is announced. A side that isn't out yet has no starters."""
    lineups = {side: {"formation": "", "starters": [], "bench": []} for side in ("home", "away")}
    for entry in rosters or []:
        lineup = lineups.get(entry.get("homeAway"))
        if lineup is None:
            continue
        lineup["formation"] = entry.get("formation") or ""
        for player in entry.get("roster") or []:
            position = (player.get("position") or {}).get("abbreviation") or ""
            lineup["starters" if player.get("starter") else "bench"].append(
                {
                    "name": (player.get("athlete") or {}).get("displayName") or "",
                    "jersey": str(player.get("jersey") or ""),
                    "position": "" if position == "SUB" else position,
                }
            )
    return lineups if any(lineup["starters"] for lineup in lineups.values()) else None


def match_report(summary: Optional[dict]) -> Optional[dict]:
    """A match's lineups, log and statistics so far, condensed from ESPN's
    match summary; None if the summary is missing or has none of them."""
    header = (summary or {}).get("header") or {}
    competition = (header.get("competitions") or [{}])[0]
    competitors = {
        competitor.get("homeAway"): competitor
        for competitor in competition.get("competitors") or []
    }
    if not {"home", "away"} <= set(competitors):
        return None
    ids = {
        side: str((competitors[side].get("team") or {}).get("id", ""))
        for side in ("home", "away")
    }
    by_team = {
        str(((entry or {}).get("team") or {}).get("id", "")): _flat_stat_values(
            entry.get("statistics")
        )
        for entry in (summary.get("boxscore") or {}).get("teams") or []
    }
    events = report_events(
        summary.get("keyEvents"), {ids["home"]: "home", ids["away"]: "away"}
    )
    stats = report_stats(
        *(logged_penalties(by_team.get(ids[side], {}), events, side) for side in ("home", "away"))
    )
    if ((competition.get("status") or {}).get("type") or {}).get("state") == "pre":
        stats = []  # all zeros, if any
    lineups = match_lineups(summary.get("rosters"))
    if not events and not stats and not lineups:
        return None

    game = summary.get("gameInfo") or {}
    referee = next(
        (
            official.get("displayName") or ""
            for official in game.get("officials") or []
            if (official.get("position") or {}).get("name") == "Referee"
        ),
        "",
    )
    shootout = {
        side: _safe_int(competitors[side].get("shootoutScore")) for side in ("home", "away")
    }
    return {
        "competition": (header.get("league") or {}).get("name") or "",
        "status_detail": ((competition.get("status") or {}).get("type") or {}).get(
            "shortDetail"
        )
        or "",
        "home_abbreviation": (competitors["home"].get("team") or {}).get("abbreviation") or "",
        "away_abbreviation": (competitors["away"].get("team") or {}).get("abbreviation") or "",
        "shootout": None if None in shootout.values() else shootout,
        "venue": (game.get("venue") or {}).get("fullName") or "",
        "attendance": _safe_int(game.get("attendance")) or None,
        "referee": referee,
        "lineups": lineups,
        "events": events,
        "stats": stats,
    }


def _clean(text: Optional[str]) -> str:
    """Flatten feed text to one plain line: no markup, entities, or control
    characters (consumers print this straight to a terminal)."""
    text = html.unescape(re.sub(r"<[^>]+>", " ", text or ""))
    text = "".join(ch if ch.isprintable() else " " for ch in text)
    return " ".join(text.split())


def _http_url(url: Optional[str]) -> str:
    """Drop tracking params, and anything that isn't a web link."""
    url = (url or "").strip().split("?", 1)[0]
    return url if re.fullmatch(r"https?://[!-~]+", url) else ""


def news_from_espn(data: Optional[dict], is_team: bool) -> list[dict]:
    items = []
    for article in (data or {}).get("articles") or []:
        title = _clean(article.get("headline"))
        # "Media" entries are video clips, not something to read.
        if not title or article.get("type") == "Media":
            continue
        published = _parse_utc(article.get("published"))
        web = (article.get("links") or {}).get("web") or {}
        items.append(
            {
                "title": title,
                "summary": _clean(article.get("description")),
                "url": _http_url(web.get("href")),
                "source": "ESPN",
                "published": _iso_z(published) if published else "",
                "is_team": is_team,
            }
        )
    return items


def news_from_rss(xml_text: Optional[str], is_team: bool) -> list[dict]:
    if not xml_text:
        return []
    try:
        root = ET.fromstring(xml_text)
    except ET.ParseError:
        log.error("could not parse RSS feed XML")
        return []

    items = []
    for item in root.findall("./channel/item"):
        title = _clean(item.findtext("title"))
        if not title:
            continue
        try:
            published = _iso_z(parsedate_to_datetime(item.findtext("pubDate") or ""))
        except (TypeError, ValueError):
            published = ""
        items.append(
            {
                "title": title,
                "summary": _clean(item.findtext("description")),
                "url": _http_url(item.findtext("link")),
                "source": "BBC",
                "published": published,
                "is_team": is_team,
            }
        )
    return items


def merge_news(
    items: list[dict], team_name: Optional[str] = None, limit: int = NEWS_LIMIT
) -> list[dict]:
    """Dedupe and sort newest first, keeping up to `limit` team stories and
    `limit` general ones — separately, so a busy general feed can't push the
    team's stories out.

    The same story often appears in both a team feed and a general one; the
    merged item counts as team news if either copy does, or if its title
    names the team.
    """
    merged: dict[str, dict] = {}
    for item in items:
        key = item["url"] or item["title"].lower()
        named = bool(team_name) and team_name.lower() in item["title"].lower()
        is_team = item["is_team"] or named
        if key in merged:
            merged[key]["is_team"] = merged[key]["is_team"] or is_team
        else:
            merged[key] = {**item, "is_team": is_team}
    newest = sorted(merged.values(), key=lambda item: item["published"], reverse=True)
    team = [item for item in newest if item["is_team"]][:limit]
    general = [item for item in newest if not item["is_team"]][:limit]
    return sorted(team + general, key=lambda item: item["published"], reverse=True)


def _is_on_date(date_str: Optional[str], now: datetime, local_tz: Any) -> bool:
    """True if `date_str` (an ESPN ISO8601 UTC timestamp) falls on the same
    calendar date as `now` when both are viewed in `local_tz`."""
    date = _parse_utc(date_str)
    if date is None:
        return False
    return date.astimezone(local_tz).date() == now.astimezone(local_tz).date()


def determine_mode(
    scoreboard_data: Optional[dict],
    fixtures_data: Optional[dict] = None,
    standings_data: Optional[dict] = None,
    headlines_xml: Optional[str] = None,
    team_id: str = DEFAULT_TEAM_ID,
    now: Optional[datetime] = None,
    local_tz: Any = timezone.utc,
) -> dict:
    """Pure mode-detection entry point.

    Given already-fetched (or hand-built, for tests) ESPN/BBC payloads,
    return a dict with a "mode" key ("live" / "matchday" / "idle") and the
    mode-specific payload. Does no I/O. `team_id` is an explicit parameter
    (not read from global config) so this stays testable without env setup —
    callers wire in the configured team's id (see Config/load_config).

    `fixtures_data`, `standings_data`, and `headlines_xml`, when provided, are
    only consulted for idle mode's next_fixture/table/headlines respectively.

    ESPN's scoreboard response (with no `dates` param) covers the current
    matchweek, not literally "today" — it can include a team's fixture days
    before or after now. "matchday" is reserved for a fixture that's actually
    on today's calendar date in `local_tz` (or already live); anything else
    found in that response is treated as not-yet-relevant and falls through
    to idle. `local_tz` defaults to UTC — pass the configured viewer timezone
    (see Config.local_tz) to judge "today" the way a person actually would.
    """
    now = now or datetime.now(timezone.utc)

    competition = find_team_competition(scoreboard_data or {}, team_id)
    if competition is not None:
        status_state = (
            (competition.get("status") or {}).get("type") or {}
        ).get("state", "pre")
        kickoff = _parse_utc(competition.get("date"))
        # Still today's match just after midnight, so full time isn't missed.
        just_played = kickoff is not None and (
            timedelta(0) <= now - kickoff <= MATCH_WINDOW
        )
        if status_state == "in" or just_played or _is_on_date(
            competition.get("date"), now, local_tz
        ):
            return classify_competition(competition, team_id)

    log.info("no match today for team %s; falling back to idle", team_id)

    table = table_slice_from_standings(standings_data, team_id)
    team_row = next((row for row in table if row.get("is_team")), None)
    team_display_name = team_row["team"] if team_row else None

    return {
        "mode": "idle",
        "idle": {
            "next_fixture": next_fixture(fixtures_data, team_id, now),
            "table": table,
            "full_table": full_table_from_standings(standings_data, team_id),
            "headlines": headlines_from_rss(
                headlines_xml, team_display_name=team_display_name
            ),
        },
    }


# --------------------------------------------------------------------------
# Output
# --------------------------------------------------------------------------


def build_sections(extras: dict, team_id: str, now: datetime) -> dict:
    """The mode-independent part of ticker.json. Pure function; any missing
    source just leaves its section empty."""
    matches = league_matches(extras.get("league_months") or [], team_id)
    table = full_table_from_standings(
        extras.get("standings"), team_id, form_by_team_id(matches)
    )
    team_row = next((row for row in table if row["is_team"]), None)
    players = players_from_roster(extras.get("roster"), extras.get("athlete_stats"))
    teams, league_averages = team_pages(
        table, extras.get("team_stats") or {}, extras.get("team_rosters") or {},
        team_id, players,
        {
            club: team_page_matches(club_matches, matches, club, now)
            for club, club_matches in (extras.get("team_matches") or {}).items()
        },
    )
    team_name = (team_row or {}).get("team") or (
        (extras.get("fixtures") or {}).get("team") or {}
    ).get("displayName")

    # Places in separate groups can't be compared.
    groups = (extras.get("standings") or {}).get("children") or []

    return {
        "team": team_name or "",
        "league": (extras.get("standings") or {}).get("name") or "",
        "standings": table,
        "live_table": live_table(table, matches, extras.get("completed_earlier"), now)
        if len(groups) == 1 else [],
        "fixtures": upcoming_fixtures(extras.get("fixtures"), team_id, now),
        "results": recent_results(extras.get("results"), team_id),
        "league_matches": league_scores(matches, now),
        "match_reports": {
            event_id: report
            for event_id, report in (extras.get("match_reports") or {}).items()
            if report
        },
        "season_stats": season_stat_groups(
            extras.get("season_stats"),
            matches_covered(
                season_values(extras.get("season_stats")), (team_row or {}).get("played")
            ),
        ),
        "players": players,
        "player_pages": player_pages(
            players, extras.get("athlete_stats") or {}, extras.get("athlete_overviews") or {}
        ),
        "teams": teams,
        "trends": club_trends(
            table, season_matches(extras, team_id), team_id, extras.get("match_xg") or {}
        )
        if len(groups) == 1 else {},
        "head_to_head": {
            event_id: meetings
            for event_id, meetings in (extras.get("head_to_head") or {}).items()
            if meetings
        },
        "league_averages": league_averages,
        "leaders": league_leaders(extras.get("leaders"), team_id),
        "news": merge_news(
            news_from_rss(extras.get("bbc_team_news"), is_team=True)
            + news_from_espn(extras.get("espn_team_news"), is_team=True)
            + news_from_rss(extras.get("bbc_news"), is_team=False)
            + news_from_espn(extras.get("espn_league_news"), is_team=False),
            team_name=team_name,
        ),
    }


def build_ticker_document(mode_result: dict, sections: Optional[dict] = None) -> dict:
    document = {**mode_result, **(sections or {})}
    document["generated_at"] = _iso_z(datetime.now(timezone.utc))
    return document


def write_ticker_json(document: dict, path: str = DEFAULT_TICKER_JSON_PATH) -> None:
    parent = os.path.dirname(path)
    if parent:
        os.makedirs(parent, exist_ok=True)
    # Written aside and renamed so a reader never sees a half-written file.
    tmp_path = f"{path}.tmp"
    with open(tmp_path, "w", encoding="utf-8") as f:
        # Compact: with every club's squad the document is a few hundred KB
        # indented, fetched every minute by each open viewer.
        json.dump(document, f, separators=(",", ":"), ensure_ascii=False)
    os.replace(tmp_path, path)
    log.info("wrote %s (mode=%s)", path, document.get("mode"))


class MatchRecorder:
    """Records the document through each of the team's matches, for the
    terminal client to replay (`-replay`) and for tests.

    A recording has a line of JSON per document: `at`, when it was generated,
    `set`, the sections that differ from the line before, and `drop`, those
    that are gone. Each report and club counts as a section of its own, named
    like "match_reports/123". `full` marks a line that starts afresh, as after
    a restart. Every line is written out whole, so losing power costs at most
    the last one.
    """

    SPLIT = ("match_reports", "teams", "player_pages", "head_to_head")

    def __init__(self, directory: str) -> None:
        self._directory = directory
        self._event_id = ""
        self._until: Optional[datetime] = None
        self._path = ""
        self._last: dict[str, Any] = {}

    def record(self, document: dict, now: datetime) -> None:
        """Never raises: a full disk mustn't stop the ticker."""
        try:
            self._record(document, now)
        except (OSError, ValueError) as exc:
            log.error("could not record the match: %s", exc)
            self._last = {}  # start afresh, in case part of a line was written

    def _record(self, document: dict, now: datetime) -> None:
        event_id = self._match_on(document, now)
        if event_id:
            if event_id != self._event_id:
                self._event_id, self._path, self._last = event_id, "", {}
            self._until = now + RECORD_AFTER
        elif self._until is None or now > self._until:
            self._event_id, self._until, self._last = "", None, {}
            return

        if not self._path:
            self._path = self._open(now)
        sections = self._sections(document)
        line: dict[str, Any] = {
            "at": document["generated_at"],
            "set": {
                key: value
                for key, value in sections.items()
                if key not in self._last or self._last[key] != value
            },
        }
        if not self._last:
            line["full"] = True
        dropped = sorted(self._last.keys() - sections.keys())
        if dropped:
            line["drop"] = dropped
        text = json.dumps(line, separators=(",", ":"), ensure_ascii=False)
        with open(self._path, "a", encoding="utf-8") as f:
            # The blank line before a fresh start ends any line cut short.
            f.write(("\n" if not self._last else "") + text + "\n")
        self._last = sections

    @staticmethod
    def _match_on(document: dict, now: datetime) -> str:
        """The event id of the team's match if it's on or its lineups are
        due, else ""."""
        if document["mode"] == "live":
            return document["live"].get("event_id") or ""
        for fixture in (document.get("fixtures") or [])[:1]:
            kickoff = _parse_utc(fixture["kickoff_utc"])
            if kickoff and kickoff - now <= LINEUP_WINDOW:
                return fixture["event_id"]
        return ""

    def _sections(self, document: dict) -> dict[str, Any]:
        sections = {}
        for key, value in document.items():
            if key in self.SPLIT:
                sections.update({f"{key}/{name}": part for name, part in value.items()})
            else:
                sections[key] = value
        return sections

    def _open(self, now: datetime) -> str:
        """The match's recording, which may exist from before a restart, after
        deleting the oldest of the others."""
        os.makedirs(self._directory, exist_ok=True)
        names = sorted(n for n in os.listdir(self._directory) if n.endswith(".jsonl"))
        name = next(
            (n for n in names if n.endswith(f"-{self._event_id}.jsonl")),
            f"{now:%Y-%m-%d}-{self._event_id}.jsonl",
        )
        others = [n for n in names if n != name]
        for old in others[: max(0, len(others) - RECORDINGS_KEPT + 1)]:
            os.remove(os.path.join(self._directory, old))
        log.info("recording the match to %s", name)
        return os.path.join(self._directory, name)


# --------------------------------------------------------------------------
# Entry point
# --------------------------------------------------------------------------

# Set by the SIGTERM/SIGINT handler; the loop's sleep is an Event.wait() on
# this so shutdown is immediate rather than waiting out a long poll interval.
_shutdown_event = threading.Event()


def _handle_shutdown_signal(signum: int, frame: Any) -> None:
    log.info("received signal %s, shutting down after this cycle", signal.Signals(signum).name)
    _shutdown_event.set()


def install_signal_handlers() -> None:
    signal.signal(signal.SIGTERM, _handle_shutdown_signal)
    signal.signal(signal.SIGINT, _handle_shutdown_signal)


def run_once(
    session: requests.Session, config: Config, cache: Optional[ExtrasCache] = None
) -> dict:
    """A single fetch-detect-write cycle."""
    now = datetime.now(timezone.utc)
    cache = cache or ExtrasCache()
    extras = fetch_extras(session, config, cache, now)

    scoreboard_url = config.scoreboard_url
    slug = current_competition_slug(
        extras["fixtures"], extras["results"], config.team_id, now, config.local_tz
    )
    if slug and slug != config.league:
        log.info("today's match is in %s, not %s", slug, config.league)
        scoreboard_url = SCOREBOARD_URL_TEMPLATE.format(league=slug)

    scoreboard_data = cache.get(
        f"scoreboard_{scoreboard_url}",
        lambda: fetch_scoreboard(session, scoreboard_url),
        ttl=0,
        max_stale=SCOREBOARD_MAX_STALE_SECONDS,
    )
    if scoreboard_url == config.scoreboard_url:
        # The league's scores were read moments earlier. Listed last, this
        # reading overrides them for the team's match, so the document can't
        # say both "FT" and "90'+6'".
        extras["league_months"].append(team_events(scoreboard_data, config.team_id))
    mode_result = determine_mode(
        scoreboard_data,
        fixtures_data=extras["fixtures"],
        standings_data=extras["standings"],
        headlines_xml=extras["bbc_news"],
        team_id=config.team_id,
        now=now,
        local_tz=config.local_tz,
    )
    log.info("mode determined: %s", mode_result["mode"])
    own_report = add_match_stats(
        session, mode_result, scoreboard_data, slug or config.league, config.team_id
    )
    # Covers cup and European matches in progress, which the league's
    # scores don't include.
    extras["match_reports"].update(own_report)
    # Also saves fetch_extras from fetching this report again, and is there to
    # fall back on if the next fetch fails.
    state = "in" if mode_result["mode"] == "live" else "post"
    for event_id, report in own_report.items():
        cache.get(f"match_report_{event_id}_{state}", lambda report=report: report, ttl=0)

    document = build_ticker_document(
        mode_result, build_sections(extras, config.team_id, now)
    )
    write_ticker_json(document, path=config.ticker_json_path)
    return document


def add_match_stats(
    session: requests.Session,
    mode_result: dict,
    scoreboard_data: Optional[dict],
    league: str,
    team_id: str,
) -> dict[str, dict]:
    """Add both teams' statistics and the event id to a live or finished
    match's payload, and return its report by event id, if there is one.

    The summary is fetched fresh every cycle rather than cached: during a
    live match that's the point.
    """
    mode = mode_result.get("mode")
    payload = mode_result.get(mode) if mode in ("live", "matchday") else None
    if payload is None or (mode == "matchday" and "final_score" not in payload):
        return {}
    competition = find_team_competition(scoreboard_data or {}, team_id) or {}
    summary = None
    if str(competition.get("id", "")).isdigit():
        summary = fetch_json(
            session,
            SUMMARY_URL_TEMPLATE.format(league=league),
            params={"event": competition["id"]},
        )
        payload["event_id"] = str(competition["id"])
    payload["stats"] = match_stats(competition, summary, team_id)
    report = match_report(summary)
    return {payload["event_id"]: report} if report and "event_id" in payload else {}


def run() -> dict:
    """Load config and run a single fetch-detect-write cycle, then return.

    Used by --once / RUN_ONCE=true, and for local testing/debugging without
    waiting on the loop.
    """
    config = load_config()
    log.info("configured for team_id=%s league=%s", config.team_id, config.league)
    session = make_session()
    return run_once(session, config)


def next_interval(document: dict, now: datetime) -> float:
    """Seconds until the next cycle: the mode's interval, but every minute
    while any other league match is on, and never sleeping through a kickoff or the
    announcement of the team's lineup."""
    interval = POLL_INTERVAL_BY_MODE.get(document["mode"], POLL_INTERVAL_IDLE)
    matches = document.get("league_matches") or []
    if any(match["state"] == "in" for match in matches):
        return min(interval, POLL_INTERVAL_LEAGUE_LIVE)
    kickoffs = [
        _parse_utc(match["kickoff_utc"])
        for match in [m for m in matches if m["state"] == "pre"]
        + (document.get("fixtures") or [])
    ]
    for kickoff in kickoffs:
        if kickoff is None or now - kickoff > KICKOFF_GRACE:
            continue
        until = (kickoff - now).total_seconds()
        interval = min(interval, max(until, POLL_INTERVAL_LEAGUE_LIVE))

    for fixture in (document.get("fixtures") or [])[:1]:
        kickoff = _parse_utc(fixture["kickoff_utc"])
        report = (document.get("match_reports") or {}).get(fixture.get("event_id")) or {}
        lineups = (report.get("lineups") or {}).values()
        if kickoff is None or (lineups and all(side["starters"] for side in lineups)):
            continue
        until = (kickoff - LINEUP_WINDOW - now).total_seconds()
        interval = min(interval, max(until, POLL_INTERVAL_LINEUPS))
    return interval


def run_loop() -> None:
    """Long-running loop: the container's main process.

    Polls at an interval depending on the mode just written (see
    POLL_INTERVAL_BY_MODE). A cycle that raises unexpectedly is logged and
    retried after a backoff (capped at the idle interval) rather than
    crashing the process or hammering the API. SIGTERM/SIGINT interrupt the
    sleep immediately for a clean shutdown.
    """
    config = load_config()
    log.info("configured for team_id=%s league=%s", config.team_id, config.league)
    install_signal_handlers()

    session = make_session()
    cache = ExtrasCache()
    recorder = None
    if config.record_matches:
        recorder = MatchRecorder(
            os.path.join(os.path.dirname(config.ticker_json_path), RECORDINGS_DIR)
        )
    backoff = INITIAL_BACKOFF_SECONDS

    while not _shutdown_event.is_set():
        try:
            document = run_once(session, config, cache)
            if recorder:
                recorder.record(document, datetime.now(timezone.utc))
        except Exception as exc:
            log.exception("cycle failed unexpectedly; retrying in %ss", backoff)
            push_kuma_heartbeat(
                session, config.kuma_push_url, "down", f"cycle failed: {exc}"
            )
            _shutdown_event.wait(backoff)
            backoff = min(backoff * 2, MAX_BACKOFF_SECONDS)
            continue

        push_kuma_heartbeat(session, config.kuma_push_url, "up", "OK")
        backoff = INITIAL_BACKOFF_SECONDS
        interval = next_interval(document, datetime.now(timezone.utc))
        log.info("next cycle in %.0fs (mode=%s)", interval, document["mode"])
        _shutdown_event.wait(interval)

    log.info("shutdown complete")


def _run_once_requested() -> bool:
    if "--once" in sys.argv[1:]:
        return True
    return os.environ.get("RUN_ONCE", "").strip().lower() in ("1", "true", "yes")


if __name__ == "__main__":
    if _run_once_requested():
        run()
    else:
        run_loop()
