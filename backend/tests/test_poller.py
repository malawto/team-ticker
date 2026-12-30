import json
import os
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from unittest import mock

from poller import (
    league_average_values,
    standings_team_ids,
    team_pages,
    EXTRAS_MAX_STALE_SECONDS,
    EXTRAS_TTL_SECONDS,
    POLL_INTERVAL_BY_MODE,
    POLL_INTERVAL_IDLE,
    POLL_INTERVAL_LIVE,
    POLL_INTERVAL_MATCHDAY,
    RECORDINGS_KEPT,
    ExtrasCache,
    MatchRecorder,
    club_trends,
    head_to_head,
    match_expected_goals,
    player_overview,
    player_stat_groups,
    previewed_matches,
    season_matches,
    add_match_stats,
    _run_once_requested,
    build_sections,
    build_ticker_document,
    current_competition_slug,
    determine_mode,
    form_by_team_id,
    full_table_from_standings,
    headlines_from_rss,
    league_leaders,
    league_matches,
    league_months,
    earlier_season_months,
    live_table,
    league_scores,
    make_session,
    match_events,
    fetch_extras,
    next_interval,
    reported_matches,
    run_once,
    scoreboard_days_under_way,
    match_report,
    match_stats,
    report_stats,
    merge_news,
    news_from_espn,
    news_from_rss,
    players_from_roster,
    played_athlete_ids,
    push_kuma_heartbeat,
    recent_results,
    season_of,
    team_matches,
    team_page_matches,
    season_stat_groups,
    table_slice_from_standings,
    upcoming_fixtures,
    write_ticker_json,
)

LIVERPOOL = {
    "id": "364",
    "displayName": "Liverpool",
}
EVERTON = {"id": "368", "displayName": "Everton"}
ARSENAL = {"id": "359", "displayName": "Arsenal"}
MAN_CITY = {"id": "382", "displayName": "Manchester City"}


def _standings_entry(team, position, played, points, goal_difference):
    return {
        "team": team,
        "stats": [
            {"name": "gamesPlayed", "value": float(played)},
            {"name": "points", "value": float(points)},
            {"name": "pointDifferential", "value": float(goal_difference)},
            {"name": "rank", "value": float(position)},
        ],
    }


def _standings_with(entries):
    return {"children": [{"standings": {"entries": entries}}]}


def _seven_team_standings():
    teams = [
        ({"id": "331", "displayName": "Brighton"}, 1, 3, 9, 6),
        ({"id": "359", "displayName": "Arsenal"}, 2, 3, 7, 5),
        ({"id": "337", "displayName": "Brentford"}, 3, 3, 6, 3),
        (LIVERPOOL, 4, 3, 6, 2),
        ({"id": "368", "displayName": "Everton"}, 5, 3, 5, 1),
        ({"id": "382", "displayName": "Manchester City"}, 6, 3, 4, 0),
        ({"id": "361", "displayName": "Newcastle United"}, 7, 3, 3, -2),
    ]
    entries = [_standings_entry(*team) for team in teams]
    return _standings_with(entries)


def _competition(state, team_score, opp_score, home_away="home",
                  opponent=EVERTON, display_clock=None, period=None,
                  short_detail=None, date="2026-08-27T19:00Z"):
    return {
        "date": date,
        "status": {
            "displayClock": display_clock,
            "period": period,
            "type": {"state": state, "shortDetail": short_detail},
        },
        "competitors": [
            {
                "homeAway": home_away,
                "team": LIVERPOOL,
                "score": str(team_score) if team_score is not None else None,
            },
            {
                "homeAway": "away" if home_away == "home" else "home",
                "team": opponent,
                "score": str(opp_score) if opp_score is not None else None,
            },
        ],
    }


def _scoreboard_with(competition):
    return {"events": [{"competitions": [competition]}]}


class DetermineModeTests(unittest.TestCase):
    def test_live_match_in_progress(self):
        competition = _competition(
            "in", 2, 1, home_away="home", opponent=EVERTON,
            display_clock="67'", period=2, short_detail="2nd Half",
        )
        result = determine_mode(_scoreboard_with(competition))

        self.assertEqual(result["mode"], "live")
        live = result["live"]
        self.assertEqual(live["opponent"], "Everton")
        self.assertEqual(live["home_away"], "home")
        self.assertEqual(live["score"], {"team": 2, "opponent": 1})
        self.assertEqual(live["clock"], "67'")

    def test_matchday_not_started(self):
        competition = _competition(
            "pre", None, None, home_away="away", opponent=MAN_CITY,
            date="2026-08-27T16:30Z",
        )
        now = datetime(2026, 8, 27, 9, 0, tzinfo=timezone.utc)
        result = determine_mode(_scoreboard_with(competition), now=now)

        self.assertEqual(result["mode"], "matchday")
        matchday = result["matchday"]
        self.assertEqual(matchday["opponent"], "Manchester City")
        self.assertEqual(matchday["home_away"], "away")
        self.assertEqual(matchday["kickoff_utc"], "2026-08-27T16:30Z")
        self.assertNotIn("final_score", matchday)

    def test_matchday_finished(self):
        competition = _competition(
            "post", 3, 0, home_away="home", opponent=ARSENAL,
            date="2026-08-27T19:00Z",
        )
        now = datetime(2026, 8, 27, 21, 0, tzinfo=timezone.utc)
        result = determine_mode(_scoreboard_with(competition), now=now)

        self.assertEqual(result["mode"], "matchday")
        matchday = result["matchday"]
        self.assertEqual(matchday["opponent"], "Arsenal")
        self.assertEqual(matchday["final_score"], {"team": 3, "opponent": 0})
        self.assertNotIn("kickoff_utc", matchday)

    def test_pre_match_not_on_today_falls_back_to_idle(self):
        # ESPN's scoreboard response covers the whole current matchweek, not
        # literally "today" — a fixture several days out shouldn't count as
        # matchday yet.
        competition = _competition(
            "pre", None, None, home_away="away", opponent=MAN_CITY,
            date="2026-08-30T16:30Z",
        )
        now = datetime(2026, 8, 27, 9, 0, tzinfo=timezone.utc)
        result = determine_mode(_scoreboard_with(competition), now=now)

        self.assertEqual(result["mode"], "idle")

    def test_post_match_from_a_previous_day_falls_back_to_idle(self):
        competition = _competition(
            "post", 3, 0, home_away="home", opponent=ARSENAL,
            date="2026-08-25T19:00Z",
        )
        now = datetime(2026, 8, 27, 9, 0, tzinfo=timezone.utc)
        result = determine_mode(_scoreboard_with(competition), now=now)

        self.assertEqual(result["mode"], "idle")

    def test_matchday_uses_local_tz_not_utc_for_the_date_boundary(self):
        # Kickoff is 2026-08-28T01:00Z — the day after `now` in UTC — but in
        # a viewer 5 hours behind UTC it's still 2026-08-27 20:00 local,
        # same calendar day as `now`. Should count as matchday.
        competition = _competition(
            "pre", None, None, home_away="home", opponent=MAN_CITY,
            date="2026-08-28T01:00Z",
        )
        now = datetime(2026, 8, 27, 15, 0, tzinfo=timezone.utc)
        local_tz = timezone(timedelta(hours=-5))

        utc_result = determine_mode(_scoreboard_with(competition), now=now)
        self.assertEqual(utc_result["mode"], "idle")

        local_result = determine_mode(
            _scoreboard_with(competition), now=now, local_tz=local_tz
        )
        self.assertEqual(local_result["mode"], "matchday")

    def test_matchday_local_tz_can_also_rule_out_a_utc_same_day_match(self):
        # Kickoff is 2026-08-27T02:00Z, same UTC calendar date as `now`
        # (2026-08-27T20:00Z) — a UTC-only check would call this matchday.
        # But 5 hours behind UTC, kickoff lands at 2026-08-26 21:00 local —
        # yesterday relative to `now`'s local date (2026-08-27 15:00). Should
        # not count as matchday yet.
        competition = _competition(
            "pre", None, None, home_away="home", opponent=MAN_CITY,
            date="2026-08-27T02:00Z",
        )
        now = datetime(2026, 8, 27, 20, 0, tzinfo=timezone.utc)
        local_tz = timezone(timedelta(hours=-5))

        utc_result = determine_mode(_scoreboard_with(competition), now=now)
        self.assertEqual(utc_result["mode"], "matchday")

        local_result = determine_mode(
            _scoreboard_with(competition), now=now, local_tz=local_tz
        )
        self.assertEqual(local_result["mode"], "idle")

    def test_live_match_counts_as_matchday_regardless_of_date_edge_cases(self):
        # A genuinely live match should never be demoted to idle by the date
        # check, even for a near-midnight kickoff.
        competition = _competition(
            "in", 1, 0, home_away="home", opponent=EVERTON,
            date="2026-08-27T23:45Z", display_clock="90+2'", period=2,
        )
        now = datetime(2026, 8, 28, 0, 5, tzinfo=timezone.utc)
        result = determine_mode(_scoreboard_with(competition), now=now)

        self.assertEqual(result["mode"], "live")

    def test_idle_with_next_fixture(self):
        scoreboard = {"events": []}
        upcoming = {
            "events": [
                {
                    "date": "2026-08-30T14:00Z",
                    "competitions": [
                        {
                            "status": {"type": {"state": "pre"}},
                            "competitors": [
                                {"homeAway": "home", "team": LIVERPOOL},
                                {"homeAway": "away", "team": MAN_CITY},
                            ],
                        }
                    ],
                }
            ]
        }
        now = datetime(2026, 8, 27, tzinfo=timezone.utc)

        result = determine_mode(scoreboard, fixtures_data=upcoming, now=now)

        self.assertEqual(result["mode"], "idle")
        next_fixture = result["idle"]["next_fixture"]
        self.assertEqual(next_fixture["opponent"], "Manchester City")
        self.assertEqual(next_fixture["kickoff_utc"], "2026-08-30T14:00Z")
        self.assertEqual(next_fixture["home_away"], "home")

    def test_idle_with_no_fixtures_data(self):
        result = determine_mode({"events": []}, fixtures_data=None)

        self.assertEqual(result["mode"], "idle")
        self.assertIsNone(result["idle"]["next_fixture"]["opponent"])

    def test_idle_ignores_past_fixtures_in_range(self):
        scoreboard = {"events": []}
        upcoming = {
            "events": [
                {
                    "date": "2026-08-23T15:30Z",
                    "competitions": [
                        {
                            "status": {"type": {"state": "post"}},
                            "competitors": [
                                {"homeAway": "away", "team": LIVERPOOL},
                                {"homeAway": "home", "team": {"id": "361", "displayName": "Newcastle United"}},
                            ],
                        }
                    ],
                }
            ]
        }
        now = datetime(2026, 8, 27, tzinfo=timezone.utc)

        result = determine_mode(scoreboard, fixtures_data=upcoming, now=now)

        self.assertEqual(result["mode"], "idle")
        self.assertIsNone(result["idle"]["next_fixture"]["opponent"])

    def test_idle_skips_non_pre_events_within_the_range(self):
        # The forward-looking range can include a match that's already live
        # or finished (e.g. a boundary/timing edge case); only "pre" fixtures
        # should ever be picked as the next fixture.
        scoreboard = {"events": []}
        upcoming = {
            "events": [
                {
                    "date": "2026-08-27T19:00Z",
                    "competitions": [
                        {
                            "status": {"type": {"state": "in"}},
                            "competitors": [
                                {"homeAway": "home", "team": LIVERPOOL},
                                {"homeAway": "away", "team": EVERTON},
                            ],
                        }
                    ],
                },
                {
                    "date": "2026-08-30T14:00Z",
                    "competitions": [
                        {
                            "status": {"type": {"state": "pre"}},
                            "competitors": [
                                {"homeAway": "away", "team": LIVERPOOL},
                                {"homeAway": "home", "team": MAN_CITY},
                            ],
                        }
                    ],
                },
            ]
        }
        now = datetime(2026, 8, 27, 12, tzinfo=timezone.utc)

        result = determine_mode(scoreboard, fixtures_data=upcoming, now=now)

        next_fixture = result["idle"]["next_fixture"]
        self.assertEqual(next_fixture["opponent"], "Manchester City")

    def test_mode_detection_works_for_a_non_liverpool_team(self):
        # Proves determine_mode isn't secretly Liverpool-specific: track
        # Arsenal (359) instead of the default team_id, using a payload
        # where Arsenal — not Liverpool — is the "team" competitor.
        competition = {
            "date": "2026-08-27T14:00Z",
            "status": {
                "displayClock": "34'",
                "period": 1,
                "type": {"state": "in", "shortDetail": "1st Half"},
            },
            "competitors": [
                {"homeAway": "home", "team": ARSENAL, "score": "1"},
                {"homeAway": "away", "team": EVERTON, "score": "0"},
            ],
        }
        result = determine_mode(_scoreboard_with(competition), team_id="359")

        self.assertEqual(result["mode"], "live")
        live = result["live"]
        self.assertEqual(live["opponent"], "Everton")
        self.assertEqual(live["home_away"], "home")
        self.assertEqual(live["score"], {"team": 1, "opponent": 0})

        # Same payload, default team_id (Liverpool) -> Liverpool isn't in
        # this match at all, so it's idle instead of live.
        idle_result = determine_mode(_scoreboard_with(competition))
        self.assertEqual(idle_result["mode"], "idle")

    def test_build_ticker_document_adds_timestamp(self):
        document = build_ticker_document({"mode": "idle", "idle": {}})
        self.assertIn("generated_at", document)
        self.assertTrue(document["generated_at"].endswith("Z"))


class TableSliceFromStandingsTests(unittest.TestCase):
    def test_returns_team_plus_context_either_side(self):
        table = table_slice_from_standings(_seven_team_standings(), "364")

        self.assertEqual(len(table), 5)  # 2 above + team + 2 below
        self.assertEqual(
            [row["team"] for row in table],
            ["Arsenal", "Brentford", "Liverpool", "Everton", "Manchester City"],
        )
        liverpool_row = table[2]
        self.assertEqual(liverpool_row["position"], 4)
        self.assertEqual(liverpool_row["played"], 3)
        self.assertEqual(liverpool_row["points"], 6)
        self.assertEqual(liverpool_row["goal_difference"], 2)
        self.assertTrue(liverpool_row["is_team"])
        self.assertFalse(table[0]["is_team"])

    def test_uses_espn_abbreviation_when_present(self):
        team_with_abbrev = {"id": "364", "displayName": "Liverpool", "abbreviation": "LIV"}
        standings = _standings_with([_standings_entry(team_with_abbrev, 1, 3, 9, 6)])

        table = table_slice_from_standings(standings, "364")

        self.assertEqual(table[0]["abbreviation"], "LIV")

    def test_falls_back_to_truncated_name_when_abbreviation_missing(self):
        # No "abbreviation" key at all - shouldn't happen with real ESPN
        # data, but a compact fallback beats omitting the field, so
        # consumers don't need a second fallback path of their own.
        team_without_abbrev = {"id": "364", "displayName": "Liverpool"}
        standings = _standings_with([_standings_entry(team_without_abbrev, 1, 3, 9, 6)])

        table = table_slice_from_standings(standings, "364")

        self.assertEqual(table[0]["abbreviation"], "LIV")

    def test_clamps_at_top_of_table(self):
        # Brighton is 1st — there's no "2 above" to include, should just
        # clamp rather than error or wrap around.
        table = table_slice_from_standings(_seven_team_standings(), "331")

        self.assertEqual(len(table), 3)  # team + 2 below only
        self.assertEqual(table[0]["team"], "Brighton")
        self.assertTrue(table[0]["is_team"])

    def test_team_not_found_returns_empty_list(self):
        # Newly promoted / not yet listed / unexpected shape - must not
        # crash, just degrade to an empty table.
        table = table_slice_from_standings(_seven_team_standings(), "999999")
        self.assertEqual(table, [])

    def test_missing_standings_data_returns_empty_list(self):
        self.assertEqual(table_slice_from_standings(None, "364"), [])
        self.assertEqual(table_slice_from_standings({}, "364"), [])

    def test_malformed_standings_shape_returns_empty_list_not_crash(self):
        self.assertEqual(table_slice_from_standings({"children": "nope"}, "364"), [])
        self.assertEqual(
            table_slice_from_standings({"children": [{"standings": None}]}, "364"), []
        )


class FullTableFromStandingsTests(unittest.TestCase):
    def test_returns_every_team_no_windowing(self):
        table = full_table_from_standings(_seven_team_standings(), "364")

        self.assertEqual(len(table), 7)
        self.assertEqual(
            [row["team"] for row in table],
            [
                "Brighton",
                "Arsenal",
                "Brentford",
                "Liverpool",
                "Everton",
                "Manchester City",
                "Newcastle United",
            ],
        )

    def test_flags_the_configured_team_wherever_it_is(self):
        table = full_table_from_standings(_seven_team_standings(), "364")

        flagged = [row["team"] for row in table if row["is_team"]]
        self.assertEqual(flagged, ["Liverpool"])

    def test_no_team_flagged_when_team_id_not_present(self):
        # Unlike table_slice_from_standings, there's no "team not found"
        # empty-list special case here - the full table just renders with
        # nothing flagged, since there's no windowing decision that depends
        # on finding the team first.
        table = full_table_from_standings(_seven_team_standings(), "999999")

        self.assertEqual(len(table), 7)
        self.assertFalse(any(row["is_team"] for row in table))

    def test_missing_standings_data_returns_empty_list(self):
        self.assertEqual(full_table_from_standings(None, "364"), [])
        self.assertEqual(full_table_from_standings({}, "364"), [])

    def test_malformed_standings_shape_returns_empty_list_not_crash(self):
        self.assertEqual(full_table_from_standings({"children": "nope"}, "364"), [])


class HeadlinesFromRssTests(unittest.TestCase):
    def _feed(self, titles):
        items = "".join(f"<item><title>{title}</title></item>" for title in titles)
        return (
            "<?xml version='1.0'?><rss><channel>"
            f"<title>BBC Sport</title>{items}"
            "</channel></rss>"
        )

    def test_returns_up_to_limit_general_headlines(self):
        titles = [f"Headline {i}" for i in range(8)]
        headlines = headlines_from_rss(self._feed(titles))

        self.assertEqual(len(headlines), 5)
        self.assertEqual(headlines, titles[:5])

    def test_team_headlines_surface_first(self):
        titles = [
            "Arsenal beat Chelsea",
            "Liverpool close in on deal for winger",
            "Transfer news roundup",
            "Villa sign new midfielder",
            "Liverpool held to draw",
            "Everton appoint new manager",
        ]
        headlines = headlines_from_rss(
            self._feed(titles), team_display_name="Liverpool", limit=4
        )

        self.assertEqual(
            headlines,
            [
                "Liverpool close in on deal for winger",
                "Liverpool held to draw",
                "Arsenal beat Chelsea",
                "Transfer news roundup",
            ],
        )

    def test_general_headlines_fill_remaining_slots_when_team_short(self):
        # Only one team-specific headline exists; the rest of the slots
        # should still fill with general news, not be left empty.
        titles = ["Liverpool sign new keeper", "General story A", "General story B"]
        headlines = headlines_from_rss(
            self._feed(titles), team_display_name="Liverpool", limit=3
        )

        self.assertEqual(len(headlines), 3)
        self.assertEqual(headlines[0], "Liverpool sign new keeper")

    def test_case_insensitive_team_match(self):
        titles = ["LIVERPOOL win again", "Other news"]
        headlines = headlines_from_rss(
            self._feed(titles), team_display_name="liverpool", limit=2
        )
        self.assertEqual(headlines[0], "LIVERPOOL win again")

    def test_empty_feed_returns_empty_list(self):
        self.assertEqual(headlines_from_rss(None), [])
        self.assertEqual(headlines_from_rss(""), [])

    def test_malformed_xml_returns_empty_list_not_crash(self):
        self.assertEqual(headlines_from_rss("<rss><channel><item>not closed"), [])
        self.assertEqual(headlines_from_rss("this is not xml at all"), [])

    def test_feed_with_no_items_returns_empty_list(self):
        empty_feed = "<?xml version='1.0'?><rss><channel><title>Empty</title></channel></rss>"
        self.assertEqual(headlines_from_rss(empty_feed), [])


class IdleModeTableAndHeadlinesIntegrationTests(unittest.TestCase):
    def test_idle_payload_wires_table_and_headlines_together(self):
        standings = _standings_with(
            [
                _standings_entry(ARSENAL, 1, 3, 9, 6),
                _standings_entry(LIVERPOOL, 2, 3, 7, 5),
                _standings_entry(EVERTON, 3, 3, 6, 3),
            ]
        )
        feed = (
            "<?xml version='1.0'?><rss><channel>"
            "<item><title>Liverpool eye January move</title></item>"
            "<item><title>General transfer roundup</title></item>"
            "</channel></rss>"
        )

        result = determine_mode(
            {"events": []},
            standings_data=standings,
            headlines_xml=feed,
        )

        self.assertEqual(result["mode"], "idle")
        self.assertEqual(len(result["idle"]["table"]), 3)
        self.assertTrue(
            any(row["is_team"] and row["team"] == "Liverpool" for row in result["idle"]["table"])
        )
        self.assertEqual(
            result["idle"]["headlines"][0], "Liverpool eye January move"
        )


class FinishedAfterMidnightTests(unittest.TestCase):
    def test_still_matchday_until_the_match_window_ends(self):
        board = _scoreboard_with(_competition("post", 2, 1, date="2026-12-21T22:30Z"))
        def mode(hour):
            return determine_mode(board, now=datetime(2026, 12, 22, hour, 15, tzinfo=timezone.utc))["mode"]
        self.assertEqual(mode(0), "matchday")
        self.assertEqual(mode(4), "idle")


class PollIntervalTests(unittest.TestCase):
    def test_interval_ordering_matches_urgency(self):
        # live should poll fastest, idle slowest.
        self.assertLess(POLL_INTERVAL_LIVE, POLL_INTERVAL_MATCHDAY)
        self.assertLess(POLL_INTERVAL_MATCHDAY, POLL_INTERVAL_IDLE)

    def test_mode_lookup_matches_spec(self):
        self.assertEqual(POLL_INTERVAL_BY_MODE["live"], 15)
        self.assertEqual(POLL_INTERVAL_BY_MODE["matchday"], 300)
        self.assertEqual(POLL_INTERVAL_BY_MODE["idle"], 900)


class RunOnceRequestedTests(unittest.TestCase):
    def test_true_when_once_flag_passed(self):
        with mock.patch("sys.argv", ["poller.py", "--once"]):
            with mock.patch.dict(os.environ, {}, clear=False):
                os.environ.pop("RUN_ONCE", None)
                self.assertTrue(_run_once_requested())

    def test_true_when_run_once_env_set(self):
        with mock.patch("sys.argv", ["poller.py"]):
            with mock.patch.dict(os.environ, {"RUN_ONCE": "true"}):
                self.assertTrue(_run_once_requested())

    def test_run_once_env_is_case_insensitive_and_accepts_1(self):
        with mock.patch("sys.argv", ["poller.py"]):
            with mock.patch.dict(os.environ, {"RUN_ONCE": "1"}):
                self.assertTrue(_run_once_requested())
            with mock.patch.dict(os.environ, {"RUN_ONCE": "TRUE"}):
                self.assertTrue(_run_once_requested())

    def test_false_by_default(self):
        with mock.patch("sys.argv", ["poller.py"]):
            with mock.patch.dict(os.environ, {}, clear=False):
                os.environ.pop("RUN_ONCE", None)
                self.assertFalse(_run_once_requested())


class PushKumaHeartbeatTests(unittest.TestCase):
    def test_noop_when_url_unset(self):
        session = mock.Mock()
        push_kuma_heartbeat(session, None, "up", "OK")
        session.get.assert_not_called()

    def test_noop_when_url_empty_string(self):
        session = mock.Mock()
        push_kuma_heartbeat(session, "", "up", "OK")
        session.get.assert_not_called()

    def test_pushes_expected_params_when_configured(self):
        session = mock.Mock()
        push_kuma_heartbeat(
            session, "https://uptime.home/api/push/abc123", "up", "OK"
        )
        session.get.assert_called_once_with(
            "https://uptime.home/api/push/abc123",
            params={"status": "up", "msg": "OK", "ping": ""},
            timeout=mock.ANY,
        )

    def test_pushes_down_status_with_message(self):
        session = mock.Mock()
        push_kuma_heartbeat(
            session,
            "https://uptime.home/api/push/abc123",
            "down",
            "cycle failed: connection refused",
        )
        args, kwargs = session.get.call_args
        self.assertEqual(kwargs["params"]["status"], "down")
        self.assertEqual(
            kwargs["params"]["msg"], "cycle failed: connection refused"
        )

    def test_long_message_is_truncated(self):
        session = mock.Mock()
        push_kuma_heartbeat(session, "https://uptime.home/api/push/abc123", "down", "x" * 500)
        _, kwargs = session.get.call_args
        self.assertEqual(len(kwargs["params"]["msg"]), 200)

    def test_failed_push_is_swallowed_not_raised(self):
        import requests

        session = mock.Mock()
        session.get.side_effect = requests.ConnectionError("Kuma is down")
        try:
            push_kuma_heartbeat(
                session, "https://uptime.home/api/push/abc123", "up", "OK"
            )
        except Exception as error:  # pylint: disable=broad-except
            self.fail(f"push_kuma_heartbeat raised unexpectedly: {error}")


class MakeSessionTests(unittest.TestCase):
    """The session is reused across cycles up to 15 minutes apart (see
    run_loop) - long enough for a remote server to have closed a pooled
    keep-alive connection, observed live as an intermittent
    RemoteDisconnected against BBC's feed. Retrying once on a fresh
    connection fixes that; these just confirm the retry policy is actually
    wired up on both adapters, not that urllib3's retry mechanics work
    (that's urllib3's own test suite's job).
    """

    def test_retries_are_configured_on_both_adapters(self):
        session = make_session()
        for scheme in ("https://", "http://"):
            adapter = session.get_adapter(scheme + "example.com")
            self.assertGreaterEqual(adapter.max_retries.total, 1)

    def test_does_not_retry_on_http_error_status(self):
        # status_forcelist must stay unset - fetch_json/fetch_text rely on
        # raise_for_status() for HTTP-level errors (e.g. a real 404/500),
        # and retrying those here would just mask/delay that.
        session = make_session()
        adapter = session.get_adapter("https://example.com")
        self.assertFalse(adapter.max_retries.status_forcelist)


NOW = datetime(2026, 12, 21, 12, 0, tzinfo=timezone.utc)


def _event(date, home, away, state="pre", score=(None, None), slug="eng.1",
           schedule_scores=False):
    def wrap(value):
        if value is None:
            return None
        return {"value": float(value)} if schedule_scores else str(value)

    return {
        "id": f"{date}{home['id']}",
        "date": date,
        "league": {"slug": slug, "shortName": slug.upper()},
        "competitions": [
            {
                "date": date,
                "status": {"type": {"state": state, "completed": state == "post"}},
                "competitors": [
                    {"homeAway": "home", "team": home, "score": wrap(score[0])},
                    {"homeAway": "away", "team": away, "score": wrap(score[1])},
                ],
            }
        ],
    }


class FixturesAndResultsTests(unittest.TestCase):
    def test_fixtures_are_sorted_and_exclude_started_matches(self):
        data = {"events": [
            _event("2027-01-09T17:15Z", EVERTON, LIVERPOOL, slug="eng.fa"),
            _event("2026-12-26T17:30Z", LIVERPOOL, ARSENAL),
            _event("2026-12-21T11:00Z", LIVERPOOL, MAN_CITY),
        ]}
        fixtures = upcoming_fixtures(data, "364", NOW)

        self.assertEqual([f["opponent"] for f in fixtures], ["Arsenal", "Everton"])
        self.assertEqual(fixtures[1]["home_away"], "away")
        self.assertEqual(fixtures[1]["competition"], "ENG.FA")

    def test_results_are_newest_first_and_read_object_scores(self):
        data = {"events": [
            _event("2026-12-12T15:00Z", LIVERPOOL, EVERTON, "post", (0, 0), schedule_scores=True),
            _event("2026-12-19T15:00Z", ARSENAL, LIVERPOOL, "post", (1, 2), schedule_scores=True),
        ]}
        results = recent_results(data, "364")

        self.assertEqual([r["opponent"] for r in results], ["Arsenal", "Everton"])
        self.assertEqual(results[0]["score"], {"team": 2, "opponent": 1})

    def test_results_skip_matches_without_a_score(self):
        data = {"events": [_event("2026-12-12T15:00Z", LIVERPOOL, EVERTON, "post")]}
        self.assertEqual(recent_results(data, "364"), [])

    def test_missing_data(self):
        self.assertEqual(upcoming_fixtures(None, "364", NOW), [])
        self.assertEqual(recent_results({}, "364"), [])


class CurrentCompetitionSlugTests(unittest.TestCase):
    def _slug(self, date, now=NOW, slug="eng.fa"):
        data = {"events": [_event(date, LIVERPOOL, ARSENAL, slug=slug)]}
        return current_competition_slug(data, None, "364", now)

    def test_finds_todays_cup_match(self):
        self.assertEqual(self._slug("2026-12-21T20:00Z"), "eng.fa")

    def test_none_when_no_match_today(self):
        self.assertIsNone(self._slug("2026-12-26T17:30Z"))

    def test_still_current_when_match_runs_past_midnight(self):
        after_midnight = datetime(2026, 12, 22, 0, 30, tzinfo=timezone.utc)
        self.assertEqual(self._slug("2026-12-21T23:00Z", now=after_midnight), "eng.fa")

    def test_rejects_slug_unsafe_for_a_url(self):
        self.assertIsNone(self._slug("2026-12-21T20:00Z", slug="../evil"))


class LeagueMatchesTests(unittest.TestCase):
    def setUp(self):
        self.matches = league_matches(
            [
                {"events": [
                    _event("2026-12-19T15:00Z", LIVERPOOL, EVERTON, "post", (2, 1)),
                    _event("2026-12-26T15:00Z", ARSENAL, LIVERPOOL, "pre", (0, 0)),
                ]},
                None,
                {"events": [_event("2026-11-19T15:00Z", EVERTON, LIVERPOOL, "post", (1, 1))]},
            ],
            "364",
        )

    def test_form_is_oldest_to_newest_and_ignores_unplayed(self):
        form = form_by_team_id(self.matches)
        self.assertEqual(form, {"364": "DW", "368": "DL"})

    def test_form_is_capped(self):
        self.assertEqual(form_by_team_id(self.matches, length=1)["364"], "W")

    def test_scores_window_and_unplayed_scores_are_null(self):
        scores = league_scores(self.matches, NOW)
        self.assertEqual([m["kickoff_utc"][:10] for m in scores], ["2026-12-19", "2026-12-26"])
        self.assertIsNone(scores[1]["home_score"])
        self.assertTrue(scores[0]["is_team"])
        self.assertIn("364", (scores[0]["home_id"], scores[0]["away_id"]))

    def test_league_months_span_year_boundary(self):
        now = datetime(2026, 12, 28, tzinfo=timezone.utc)
        self.assertEqual(league_months(now), ["202611", "202612", "202701"])


class MatchEventsTests(unittest.TestCase):
    def test_keeps_goals_and_reds_only(self):
        def detail(team, **flags):
            return {"team": {"id": team}, "clock": {"displayValue": "10'"},
                    "athletesInvolved": [{"displayName": "Player"}], **flags}

        events = match_events({"details": [
            detail("364", scoringPlay=True),
            detail("368", yellowCard=True),
            detail("364", scoringPlay=True, ownGoal=True),
            detail("368", redCard=True),
            detail("364", scoringPlay=True, shootout=True),
        ]}, "364")

        self.assertEqual(
            [(e["kind"], e["side"]) for e in events],
            [("goal", "team"), ("own_goal", "team"), ("red_card", "opponent")],
        )

    def test_missing_details(self):
        self.assertEqual(match_events({}, "364"), [])


class NewsTests(unittest.TestCase):
    RSS = (
        "<rss><channel><item><title>Reds &amp;amp; Blues</title>"
        "<description>&lt;b&gt;Bold&lt;/b&gt; text</description>"
        "<link>https://bbc.example/a?at_medium=RSS</link>"
        "<pubDate>Mon, 21 Dec 2026 12:01:07 GMT</pubDate></item></channel></rss>"
    )

    def test_rss_item_is_normalized(self):
        self.assertEqual(news_from_rss(self.RSS, is_team=True), [{
            "title": "Reds & Blues", "summary": "Bold text",
            "url": "https://bbc.example/a", "source": "BBC",
            "published": "2026-12-21T12:01:07Z", "is_team": True,
        }])

    def test_malformed_rss(self):
        self.assertEqual(news_from_rss("nope", is_team=False), [])
        self.assertEqual(news_from_rss(None, is_team=False), [])

    def test_espn_skips_videos_and_strips_escapes_and_odd_urls(self):
        news = news_from_espn({"articles": [
            {"headline": "Clip", "type": "Media"},
            {"headline": "Bad\x1b[31m title", "type": "Story",
             "links": {"web": {"href": "file:///etc/passwd"}}},
        ]}, is_team=False)

        self.assertEqual(len(news), 1)
        self.assertNotIn("\x1b", news[0]["title"])
        self.assertEqual(news[0]["url"], "")

    def _item(self, title, published, url="", is_team=False):
        return {"title": title, "summary": "", "url": url, "source": "BBC",
                "published": published, "is_team": is_team}

    def test_merge_dedupes_sorts_and_flags_team(self):
        merged = merge_news([
            self._item("Old", "2026-12-01T00:00:00Z", "https://x/1"),
            self._item("Old", "2026-12-01T00:00:00Z", "https://x/1", is_team=True),
            self._item("Liverpool win", "2026-12-02T00:00:00Z", "https://x/2"),
        ], team_name="Liverpool")

        self.assertEqual([m["title"] for m in merged], ["Liverpool win", "Old"])
        self.assertTrue(all(m["is_team"] for m in merged))

    def test_general_news_cannot_crowd_out_team_news(self):
        items = [self._item(f"G{i}", f"2026-12-2{i}T00:00:00Z") for i in range(5)]
        items.append(self._item("Team", "2026-12-01T00:00:00Z", is_team=True))
        merged = merge_news(items, limit=2)
        self.assertEqual([m["title"] for m in merged], ["G4", "G3", "Team"])


class ExtrasCacheTests(unittest.TestCase):
    def setUp(self):
        self.time = 0.0
        self.cache = ExtrasCache(clock=lambda: self.time)

    def test_fetches_once_within_ttl(self):
        fetch = mock.Mock(return_value={"a": 1})
        self.cache.get("k", fetch)
        self.cache.get("k", fetch)
        fetch.assert_called_once()

    def test_failed_refresh_reuses_last_good_copy_until_too_old(self):
        self.cache.get("k", lambda: "good")
        self.time = EXTRAS_TTL_SECONDS + 1
        self.assertEqual(self.cache.get("k", lambda: None), "good")
        self.time = EXTRAS_MAX_STALE_SECONDS + 1
        self.assertIsNone(self.cache.get("k", lambda: None))

    def test_per_key_ttl(self):
        fetch = mock.Mock(return_value="v")
        self.cache.get("k", fetch, ttl=3600)
        self.time = EXTRAS_TTL_SECONDS + 1
        self.cache.get("k", fetch, ttl=3600)
        fetch.assert_called_once()
        self.time = 3601
        self.cache.get("k", fetch, ttl=3600)
        self.assertEqual(fetch.call_count, 2)


class DocumentTests(unittest.TestCase):
    def test_sections_degrade_to_empty_when_every_source_is_down(self):
        sections = build_sections({}, "364", NOW)
        self.assertEqual(sections["standings"], [])
        self.assertEqual(sections["news"], [])
        self.assertEqual(sections["team"], "")

    def test_write_replaces_file_and_leaves_no_temp(self):
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "ticker.json")
            write_ticker_json({"mode": "idle"}, path)
            write_ticker_json({"mode": "live"}, path)
            with open(path, encoding="utf-8") as f:
                self.assertEqual(json.load(f), {"mode": "live"})
            self.assertEqual(os.listdir(folder), ["ticker.json"])


def _stats(**values):
    return [{"stats": [{"name": name, "value": value} for name, value in values.items()]}]


class SeasonStatsTests(unittest.TestCase):
    def test_season_of_reads_year_and_type(self):
        standings = {"season": {"year": 2026},
                     "children": [{"standings": {"seasonType": 1, "entries": []}}]}
        self.assertEqual(season_of(standings), {"year": 2026, "season_type": 1})
        self.assertIsNone(season_of({"children": [{}]}))
        self.assertIsNone(season_of(None))

    def test_groups_compute_percentages_and_skip_missing_stats(self):
        data = {"splits": {"categories": _stats(
            totalGoals=20, totalShots=200, shotsOnTarget=50, avgExpectedGoals=1.5,
            accuratePasses=800, totalPasses=1000, yellowCards=10,
            savePct=0.007,  # wrong in ESPN's data; must not be shown
        )}}
        groups = {g["title"]: {r["label"]: r for r in g["stats"]}
                  for g in season_stat_groups(data, played=10)}

        self.assertEqual(groups["Attack"]["Goals"], {"label": "Goals", "value": "20", "per_game": "2.0",
                                                   "number": 2.0, "better": "high"})
        self.assertEqual(groups["Attack"]["Shot accuracy"]["value"], "25%")
        self.assertEqual(groups["Attack"]["Expected goals"]["value"], "15.0")
        self.assertEqual(groups["Possession"]["Pass accuracy"]["value"], "80%")
        self.assertNotIn("Defence", groups)
        self.assertNotIn("Big chances created", groups["Attack"])

    def test_foul_differential_is_fouls_won_minus_committed(self):
        data = {"splits": {"categories": _stats(foulsCommitted=218, foulsSuffered=158)}}
        rows = {r["label"]: r for r in season_stat_groups(data, played=16)[0]["stats"]}
        self.assertEqual(rows["Foul differential"], {"label": "Foul differential", "value": "-60", "per_game": "-3.8",
                                                     "number": -3.75, "better": "high"})
        data = {"splits": {"categories": _stats(foulsCommitted=10, foulsSuffered=12)}}
        rows = {r["label"]: r for r in season_stat_groups(data, played=0)[0]["stats"]}
        self.assertEqual(rows["Foul differential"]["value"], "+2")
        data = {"splits": {"categories": _stats(foulsCommitted=10)}}
        rows = {r["label"]: r for r in season_stat_groups(data, played=1)[0]["stats"]}
        self.assertNotIn("Foul differential", rows)

    def test_no_data(self):
        self.assertEqual(season_stat_groups(None, 10), [])
        self.assertEqual(season_stat_groups({"splits": {}}, 0), [])


class PlayersTests(unittest.TestCase):
    def _athlete(self, name, athlete_id="1", **values):
        athlete = {"id": athlete_id, "displayName": name, "jersey": "9",
                   "position": {"abbreviation": "F"}}
        if values:
            athlete["statistics"] = {"splits": {"categories": _stats(**values)}}
        return athlete

    def test_players_who_have_played_most_appearances_first(self):
        players = players_from_roster({"athletes": [
            self._athlete("Bench", appearances=0),
            self._athlete("Unused"),
            self._athlete("Sub", appearances=3, subIns=3, totalGoals=1),
            self._athlete("Starter", appearances=10, subIns=2, goalAssists=4),
        ]})

        self.assertEqual([p["name"] for p in players], ["Starter", "Sub"])
        self.assertEqual(players[0]["starts"], 8)
        self.assertEqual(players[0]["assists"], 4)
        self.assertEqual(players[1]["goals"], 1)

    def test_no_data(self):
        self.assertEqual(players_from_roster(None), [])
        self.assertEqual(played_athlete_ids(None), [])

    def test_minutes_come_from_per_player_stats(self):
        roster = {"athletes": [
            self._athlete("Keeper", "10", appearances=16),
            self._athlete("Missing", "11", appearances=2),
            self._athlete("Bench", "12", appearances=0),
            self._athlete("Bad id", "x", appearances=1),
        ]}
        self.assertEqual(played_athlete_ids(roster), ["10", "11"])
        players = players_from_roster(roster, {
            "10": {"splits": {"categories": _stats(minutes=1440, appearances=16)}},
            "11": None,
        })
        minutes = {p["name"]: p["minutes"] for p in players}
        self.assertEqual(minutes, {"Keeper": 1440, "Missing": None, "Bad id": None})


class TeamPageMatchesTests(unittest.TestCase):
    def test_last_and_next_in_all_competitions(self):
        schedule = [
            _event(f"2026-12-{day:02}T15:00Z", ARSENAL, EVERTON, "post", (day, 0))
            for day in range(1, 8)
        ] + [
            _event("2027-01-09T15:00Z", EVERTON, ARSENAL, slug="eng.fa"),
            _event("2027-01-02T15:00Z", ARSENAL, MAN_CITY),
        ]
        page = team_page_matches(team_matches({"events": schedule}, "359"), [], "359", NOW)
        self.assertEqual([m["score"]["team"] for m in page["results"]], [7, 6, 5, 4, 3])
        self.assertEqual([m["opponent"] for m in page["fixtures"]],
                         ["Manchester City", "Everton"])
        self.assertEqual(page["fixtures"][1]["competition"], "ENG.FA")

    def test_league_match_finished_since_the_schedule_was_fetched(self):
        date = "2026-12-21T09:00Z"
        old = _event("2026-12-12T15:00Z", ARSENAL, LIVERPOOL, "post", (0, 0))
        schedule = team_matches({"events": [old, _event(date, EVERTON, ARSENAL)]}, "359")
        league = league_matches(
            [{"events": [old, _event(date, EVERTON, ARSENAL, "post", (1, 3))]}], "364")
        page = team_page_matches(schedule, league, "359", NOW)
        self.assertEqual([m["opponent"] for m in page["results"]], ["Everton", "Liverpool"])
        self.assertEqual(page["results"][0]["score"], {"team": 3, "opponent": 1})
        self.assertEqual(page["results"][0]["home_away"], "away")
        self.assertEqual(page["results"][0]["competition"], "ENG.1")
        self.assertEqual(page["fixtures"], [])


class TeamPagesTests(unittest.TestCase):
    def test_standings_team_ids_in_table_order(self):
        standings = {"children": [{"standings": {"entries": [
            {"team": {"id": "364"}}, {"team": {"id": "359"}}, {"team": {}}, {"team": {"id": "364"}},
        ]}}]}
        self.assertEqual(standings_team_ids(standings), ["364", "359"])
        self.assertEqual(standings_team_ids(None), [])

    def test_league_average_values_skips_missing(self):
        self.assertEqual(
            league_average_values([{"a": 1, "b": 4}, {"a": 3}]), {"a": 2, "b": 4})
        self.assertEqual(league_average_values([]), {})

    def test_pages_for_every_club_and_league_averages(self):
        def season(goals, fouls):
            return {"splits": {"categories": _stats(totalGoals=goals, foulsCommitted=fouls)}}

        table = [
            {"team_id": "364", "team": "Liverpool", "abbreviation": "LIV", "played": 10},
            {"team_id": "359", "team": "Arsenal", "abbreviation": "ARS", "played": 10},
            {"team_id": "1", "team": "No Data", "abbreviation": "NOD", "played": 10},
            {"team_id": "", "team": "No Id", "abbreviation": "NID", "played": 10},
        ]
        roster = {"athletes": [{"id": "9", "displayName": "Saka",
                                "statistics": {"splits": {"categories": _stats(appearances=5)}}}]}
        own_players = [{"name": "Salah", "minutes": 900}]
        teams, averages = team_pages(
            table, {"364": season(20, 100), "359": season(30, 140)},
            {"359": roster}, "364", own_players)

        self.assertEqual(sorted(teams), ["1", "359", "364"])
        self.assertEqual(teams["364"]["players"], own_players)
        self.assertEqual([p["name"] for p in teams["359"]["players"]], ["Saka"])
        self.assertIsNone(teams["359"]["players"][0]["minutes"])
        self.assertEqual(teams["1"]["season_stats"], [])
        self.assertEqual(teams["359"]["season_stats"][0]["stats"][0]["value"], "30")

        rows = {r["label"]: r for g in averages for r in g["stats"]}
        self.assertEqual(rows["Goals"]["value"], "25")
        self.assertEqual(rows["Goals"]["number"], 2.5)
        self.assertEqual(rows["Fouls committed"]["per_game"], "12.0")
        self.assertEqual(rows["Fouls committed"]["better"], "low")

    def test_stats_behind_the_standings(self):
        # ESPN's stats still lack the latest match, which the table has.
        season = {"splits": {"categories": _stats(
            appearances=16, foulsCommitted=218, avgExpectedGoals=1.755)}}
        standings = {"children": [{"standings": {"entries": [{
            "team": {"id": "364", "displayName": "Liverpool"},
            "stats": [{"name": "gamesPlayed", "value": 17}]}]}}]}
        sections = build_sections(
            {"standings": standings, "season_stats": season, "team_stats": {"364": season}},
            "364", NOW)
        self.assertEqual(sections["standings"][0]["played"], 17)
        self.assertEqual(sections["teams"]["364"]["stats_played"], 16)
        for groups in (sections["season_stats"], sections["league_averages"],
                       sections["teams"]["364"]["season_stats"]):
            rows = {r["label"]: r for g in groups for r in g["stats"]}
            self.assertEqual(rows["Fouls committed"]["per_game"], "13.6")
            self.assertEqual(rows["Expected goals"]["value"], "28.1")

    def test_no_data(self):
        self.assertEqual(team_pages([], {}, {}, "364", []), ({}, []))


class LeagueLeadersTests(unittest.TestCase):
    def test_reads_goals_and_assists_and_flags_team(self):
        def leader(name, team_id, value):
            return {"value": float(value), "displayValue": f"Matches: 16, Goals: {value}",
                    "athlete": {"displayName": name, "team": {"id": team_id, "displayName": "T"}}}

        data = {"stats": [
            {"name": "goalsLeaders", "leaders": [leader("A", "382", 15), leader("B", "364", 9)]},
            {"name": "assistsLeaders", "leaders": [leader("C", "364", 6)]},
            {"name": "other", "leaders": [leader("D", "1", 1)]},
        ]}
        leaders = league_leaders(data, "364", limit=1)

        self.assertEqual(leaders["goals"], [
            {"player": "A", "team": "T", "value": 15, "matches": 16, "is_team": False}])
        self.assertTrue(leaders["assists"][0]["is_team"])

    def test_no_data(self):
        self.assertEqual(league_leaders(None, "364"), {"goals": [], "assists": []})


class MatchStatsTests(unittest.TestCase):
    COMPETITION = {"id": "401", "competitors": [
        {"team": {"id": "364"}, "statistics": [
            {"name": "possessionPct", "displayValue": "56.7"},
            {"name": "totalShots", "displayValue": "4"}]},
        {"team": {"id": "368"}, "statistics": [
            {"name": "possessionPct", "displayValue": "43.3"},
            {"name": "totalShots", "displayValue": "2"}]},
    ]}

    def test_prefers_the_summary_boxscore(self):
        summary = {"boxscore": {"teams": [
            {"team": {"id": "368"}, "statistics": [
                {"name": "totalShots", "displayValue": "2"},
                {"name": "accuratePasses", "displayValue": "80"},
                {"name": "totalPasses", "displayValue": "100"}]},
            {"team": {"id": "364"}, "statistics": [
                {"name": "totalShots", "displayValue": "5"},
                {"name": "accuratePasses", "displayValue": "90"},
                {"name": "totalPasses", "displayValue": "100"}]},
        ]}}
        self.assertEqual(match_stats(self.COMPETITION, summary, "364"), [
            {"label": "Shots", "team": "5", "opponent": "2"},
            {"label": "Pass accuracy", "team": "90%", "opponent": "80%"},
        ])

    def test_falls_back_to_scoreboard_statistics(self):
        self.assertEqual(match_stats(self.COMPETITION, None, "364"), [
            {"label": "Possession", "team": "57%", "opponent": "43%"},
            {"label": "Shots", "team": "4", "opponent": "2"},
        ])

    def test_added_only_to_live_or_finished_matches(self):
        session = mock.Mock()
        scoreboard = {"events": [{"competitions": [self.COMPETITION]}]}
        with mock.patch("poller.fetch_json", return_value=None) as fetch:
            upcoming = {"mode": "matchday", "matchday": {"kickoff_utc": "x"}}
            add_match_stats(session, upcoming, scoreboard, "eng.1", "364")
            self.assertNotIn("stats", upcoming["matchday"])
            fetch.assert_not_called()

            live = {"mode": "live", "live": {}}
            self.assertEqual(add_match_stats(session, live, scoreboard, "eng.fa", "364"), {})
            self.assertEqual(live["live"]["event_id"], "401")
            self.assertEqual(live["live"]["stats"][1]["label"], "Shots")
            self.assertIn("eng.fa/summary", fetch.call_args.args[1])
            self.assertEqual(fetch.call_args.kwargs["params"], {"event": "401"})


def _key_event(slug, team=None, *names, clock="10'", scoring=False, shootout=False):
    return {
        "type": {"type": slug}, "clock": {"displayValue": clock},
        "scoringPlay": scoring, "shootout": shootout,
        **({"team": {"id": team}} if team else {}),
        "participants": [{"athlete": {"displayName": name}} for name in names],
    }


def _summary(events=(), home_stats=None, away_stats=None, **competitor):
    def side(home_away, team, stats):
        return {"team": team, "statistics": [
            {"name": k, "displayValue": str(v)} for k, v in (stats or {}).items()]}
    return {
        "header": {"league": {"name": "FA Cup"}, "competitions": [{
            "status": {"type": {"shortDetail": "FT"}},
            "competitors": [
                {"homeAway": "home", "team": {**EVERTON, "abbreviation": "EVE"}, **competitor},
                {"homeAway": "away", "team": {**LIVERPOOL, "abbreviation": "LIV"}, **competitor},
            ]}]},
        "boxscore": {"teams": [side("home", EVERTON, home_stats), side("away", LIVERPOOL, away_stats)]},
        "keyEvents": list(events),
        "gameInfo": {"venue": {"fullName": "Goodison"}, "attendance": 100,
                     "officials": [{"displayName": "Ref", "position": {"name": "Referee"}}]},
    }


class MatchReportTests(unittest.TestCase):
    def test_log_has_running_score_and_skips_noise(self):
        report = match_report(_summary([
            _key_event("kickoff"),
            _key_event("goal---header", "368", "Scorer", "Assister", scoring=True),
            _key_event("start-delay", "368"),
            _key_event("halftime"),
            _key_event("own-goal", "364", "Unlucky", scoring=True),
            _key_event("penalty---saved", "368", "Misser"),
            _key_event("substitution", "364", "On", "Off"),
            _key_event("penalty---scored", "364", "Taker", scoring=True),
            _key_event("penalty---scored", "364", "Shootout", scoring=True, shootout=True),
        ]))
        self.assertEqual(
            [(e["kind"], e["side"], e["home_score"], e["away_score"]) for e in report["events"]],
            [("goal", "home", 1, 0), ("half_time", "", 1, 0), ("own_goal", "away", 1, 1),
             ("penalty_saved", "home", 1, 1), ("substitution", "away", 1, 1), ("penalty", "away", 1, 2)],
        )
        self.assertEqual(report["events"][0]["other_player"], "Assister")
        self.assertEqual(report["events"][2]["other_player"], "")
        self.assertEqual((report["home_abbreviation"], report["competition"]), ("EVE", "FA Cup"))
        self.assertEqual((report["venue"], report["attendance"], report["referee"]), ("Goodison", 100, "Ref"))
        self.assertIsNone(report["shootout"])

    def test_lineups_before_kickoff(self):
        def player(name, number, position, starter):
            return {"starter": starter, "jersey": number, "athlete": {"displayName": name},
                    "position": {"abbreviation": position}}
        summary = _summary((), {"totalShots": 0}, {"totalShots": 0})
        summary["header"]["competitions"][0]["status"]["type"]["state"] = "pre"
        summary["rosters"] = [{"homeAway": "home"}, {"homeAway": "away", "roster": []}]
        self.assertIsNone(match_report(summary))  # not out yet
        summary["rosters"][1] = {"homeAway": "away", "formation": "4-3-3", "roster": [
            player("Keeper", "1", "G", True), player("Reserve", "7", "SUB", False)]}
        report = match_report(summary)
        self.assertEqual(report["stats"], [])
        self.assertEqual(report["lineups"], {
            "home": {"formation": "", "starters": [], "bench": []},
            "away": {"formation": "4-3-3",
                     "starters": [{"name": "Keeper", "jersey": "1", "position": "G"}],
                     "bench": [{"name": "Reserve", "jersey": "7", "position": ""}]},
        })

    def test_shootout_score(self):
        report = match_report(_summary([_key_event("halftime")], shootoutScore=6.0))
        self.assertEqual(report["shootout"], {"home": 6, "away": 6})

    def test_penalties_are_counted_from_the_log(self):
        def penalties(events, home_taken, away_taken):
            report = match_report(_summary(events, *(
                {"penaltyKickGoals": 0, "penaltyKickShots": n} for n in (home_taken, away_taken))))
            return [(r["home"], r["away"]) for r in (report or {"stats": []})["stats"]]
        scored = _key_event("penalty---scored", "368", "Taker", scoring=True)
        saved = _key_event("penalty---saved", "368", "Taker")
        shootout = _key_event("penalty---scored", "364", "Taker", scoring=True, shootout=True)
        self.assertEqual(penalties([scored, shootout], 1, 0), [("1/1 (100%)", "0/0")])
        self.assertEqual(penalties([scored, saved], 2, 0), [("1/2 (50%)", "0/0")])
        self.assertEqual(penalties([shootout], 0, 0), [])
        self.assertEqual(penalties([], 1, 0), [])  # the log is behind

    def test_stats_without_events_and_neither(self):
        shots = {"totalShots": 5}
        self.assertEqual(match_report(_summary((), shots, shots))["events"], [])
        self.assertIsNone(match_report(_summary()))
        self.assertIsNone(match_report(None))
        self.assertIsNone(match_report({"header": {}}))

    def test_stat_rows(self):
        rows = report_stats(
            {"totalShots": 5, "foulsCommitted": 9, "saves": 3, "accuratePasses": 80, "totalPasses": 100,
             "penaltyKickGoals": 0, "penaltyKickShots": 0, "wonCorners": 4, "offsides": 1},
            {"totalShots": 5, "foulsCommitted": 4, "saves": 1, "accuratePasses": 90, "totalPasses": 200,
             "penaltyKickGoals": 0, "penaltyKickShots": 0, "wonCorners": 6},
        )
        self.assertEqual([tuple(r.values()) for r in rows], [
            ("Shots", "5", "5", ""),
            ("Corners", "4", "6", "away"),
            ("Passes completed", "80/100 (80%)", "90/200 (45%)", "home"),
            ("Saves", "3", "1", ""),
            ("Fouls committed", "9", "4", "away"),
        ])

    def test_reported_matches_covers_league_scores_and_results(self):
        def event(event_id, *args, **kwargs):
            return {**_event(*args, **kwargs), "id": event_id}
        extras = {
            "league_months": [{"events": [
                event("1", "2026-12-19T15:00Z", ARSENAL, EVERTON, "post", (2, 1)),
                event("2", "2026-12-26T15:00Z", ARSENAL, LIVERPOOL, "pre", (0, 0)),
                event("6", "2026-12-21T11:00Z", ARSENAL, EVERTON, "in", (1, 0)),
                event("3", "2026-11-19T15:00Z", ARSENAL, EVERTON, "post", (2, 1)),
            ]}],
            "results": {"events": [
                event("4", "2026-11-12T15:00Z", LIVERPOOL, EVERTON, "post", (0, 0), schedule_scores=True),
                event("../5", "2026-11-13T15:00Z", LIVERPOOL, EVERTON, "post", (0, 0), schedule_scores=True),
            ]},
        }
        self.assertEqual(
            {k: m["state"] for k, m in reported_matches(extras, "364", NOW).items()},
            {"1": "post", "4": "post", "6": "in"},
        )

    def test_reported_matches_covers_matches_about_to_start(self):
        extras = {
            "league_months": [{"events": [
                {**_event("2026-12-26T15:00Z", ARSENAL, EVERTON), "id": "1"}]}],
            "fixtures": {"events": [
                {**_event("2026-12-26T15:30Z", LIVERPOOL, MAN_CITY, slug="eng.fa"), "id": "2"}]},
        }
        def due(hour, minute):
            now = datetime(2026, 12, 26, hour, minute, tzinfo=timezone.utc)
            return {k: m["state"] for k, m in reported_matches(extras, "364", now).items()}
        self.assertEqual(due(13, 0), {})
        self.assertEqual(due(13, 40), {"1": "pre"})
        self.assertEqual(due(14, 10), {"2": "pre", "1": "pre"})
        self.assertEqual(due(16, 0), {})  # postponed


class LiveTableTests(unittest.TestCase):
    NOW = datetime(2026, 12, 26, 16, 0, tzinfo=timezone.utc)
    EARLIER = {"359": 2, "368": 2, "364": 3, "382": 3}

    def _standings(self, **more):
        rows = {
            "Arsenal": (ARSENAL, 1, 3, 7, 5), "Everton": (EVERTON, 2, 3, 6, 4),
            "Liverpool": (LIVERPOOL, 3, 3, 6, 2), "City": (MAN_CITY, 4, 3, 5, 1), **more}
        table = full_table_from_standings(
            _standings_with([_standings_entry(*row) for row in rows.values()]), "364")
        table[0]["zone"] = "Champions League"
        return table

    def _live(self, table, *events, earlier=EARLIER):
        played = _event("2026-12-10T15:00Z", ARSENAL, EVERTON, "post", (0, 0))
        matches = league_matches([{"events": [played, *events]}], "364")
        return [(row["team"], row["position"], row["points"], row["played"], row["change"], row["playing"])
                for row in live_table(table, matches, earlier, self.NOW)]

    def _match(self, state="in", score=(1, 0)):
        return _event("2026-12-26T14:15Z", LIVERPOOL, ARSENAL, state, score)

    AHEAD = [("Liverpool", 1, 9, 4, 2, True), ("Arsenal", 2, 7, 4, -1, True),
             ("Everton", 3, 6, 3, -1, False), ("Manchester City", 4, 5, 3, 0, False)]

    def test_adds_matches_in_progress(self):
        self.assertEqual(self._live(self._standings(), self._match()), self.AHEAD)
        self.assertEqual(self._live(self._standings(), self._match(), earlier=None), self.AHEAD)
        matches = league_matches([{"events": [self._match()]}], "364")
        table = live_table(self._standings(), matches, None, self.NOW)
        self.assertEqual([row["zone"] for row in table], ["Champions League", "", "", ""])
        self.assertEqual((table[0]["goal_difference"], table[1]["goal_difference"]), (3, 4))

    def test_nothing_to_add(self):
        self.assertEqual(self._live(self._standings()), [])
        self.assertEqual(self._live(self._standings(), self._match("pre", (0, 0))), [])
        self.assertEqual(self._live([], self._match()), [])

    def test_never_counts_a_match_twice_or_drops_it(self):
        # Finished, but the standings don't have it yet.
        behind = self._live(self._standings(), self._match("post"))
        self.assertEqual([row[:5] for row in behind], [row[:5] for row in self.AHEAD])
        self.assertFalse(any(row[5] for row in behind))
        # The standings already have it, whether or not it shows as finished.
        counted = self._standings(Arsenal=(ARSENAL, 1, 4, 7, 4), Liverpool=(LIVERPOOL, 3, 4, 9, 3))
        for state in ("in", "post"):
            self.assertEqual(self._live(counted, self._match(state)), [])

    def test_level_teams_keep_their_order_without_a_goals_rule(self):
        # Liverpool above Everton on 6 points despite the worse difference:
        # not a league that goes by goals.
        table = self._standings(Everton=(LIVERPOOL, 2, 3, 6, 2), Liverpool=(EVERTON, 3, 3, 6, 4))
        order = [row[0] for row in self._live(table, _event("2026-12-26T15:00Z", MAN_CITY, ARSENAL, "in", (1, 1)))]
        self.assertEqual(order, ["Arsenal", "Liverpool", "Everton", "Manchester City"])

    def test_earlier_season_months(self):
        def months(start):
            return earlier_season_months({"season": {"startDate": start}}, self.NOW)
        self.assertEqual(months("2026-08-10T04:00Z"), ["202608", "202609", "202610"])
        self.assertEqual(months("2026-12-01T04:00Z"), [])
        self.assertIsNone(earlier_season_months(None, self.NOW))

    def test_sections_count_earlier_months(self):
        extras = {
            "standings": _standings_with([_standings_entry(LIVERPOOL, 1, 4, 9, 3), _standings_entry(ARSENAL, 2, 4, 7, 4)]),
            "league_months": [{"events": [self._match()]}],
        }
        self.assertEqual(build_sections({**extras, "completed_earlier": {"364": 3, "359": 3}}, "364", self.NOW)["live_table"], [])
        live = build_sections({**extras, "completed_earlier": {"364": 4, "359": 4}}, "364", self.NOW)["live_table"]
        self.assertEqual([row["points"] for row in live], [12, 7])


class LiveLeagueMatchTests(unittest.TestCase):
    KICKOFF = datetime(2026, 12, 26, 15, 0, tzinfo=timezone.utc)

    def _month(self, state, score, date="2026-12-26T15:00Z"):
        return {"events": [{**_event(date, ARSENAL, EVERTON, state, score), "id": "77"}]}

    def test_days_under_way(self):
        def days(minutes, state="pre"):
            return scoreboard_days_under_way(
                [None, self._month(state, (0, 0))], "364", self.KICKOFF + timedelta(minutes=minutes))
        self.assertEqual(days(-1), [])
        self.assertEqual(days(0), ["20261226"])
        self.assertEqual(days(100, "in"), ["20261226"])
        self.assertEqual(days(100, "post"), [])
        self.assertEqual(days(300, "in"), [])
        # ESPN's days are US Eastern: 01:00 UTC is still the day before.
        late = self._month("in", (0, 0), "2026-12-27T01:00Z")
        self.assertEqual(
            scoreboard_days_under_way([late], "364", datetime(2026, 12, 27, 2, tzinfo=timezone.utc)),
            ["20261226"])

    def test_day_scoreboard_overrides_the_cached_month_through_full_time(self):
        clock = [0.0]
        cache = ExtrasCache(clock=lambda: clock[0])
        config = mock.Mock(team_id="364", league="eng.1", scoreboard_url="http://x/eng.1/scoreboard",
                           standings_url="s", bbc_team_slug=None)
        day = {"response": self._month("in", (1, 0))}
        goal = _key_event("goal", "368", "Scorer", scoring=True)
        summaries = []

        def fetch(session, url, params=None):
            params = params or {}
            if url.endswith("/summary"):
                summaries.append(params["event"])
                return _summary([goal] * len(summaries))
            if params.get("dates") == "20261226":
                return day["response"]
            if params.get("dates") == "202612":
                return self._month("pre", (0, 0))
            return None

        def cycle(minutes):
            clock[0] = minutes * 60.0
            now = self.KICKOFF + timedelta(minutes=minutes)
            extras = fetch_extras(mock.Mock(), config, cache, now)
            sections = build_sections(extras, "364", now)
            match = sections["league_matches"][0]
            report = sections["match_reports"].get("77")
            return match["state"], match["home_score"], report and len(report["events"])

        with mock.patch("poller.fetch_json", side_effect=fetch), \
                mock.patch("poller.fetch_headlines_xml", return_value=None), \
                mock.patch("poller.fetch_standings", return_value=None):
            self.assertEqual(cycle(1), ("in", 1, 1))
            self.assertEqual(cycle(2), ("in", 1, 2))  # refetched every cycle
            day["response"] = None
            self.assertEqual(cycle(3)[:2], ("in", 1))  # a failure keeps the last score
            day["response"] = self._month("post", (2, 0))
            self.assertEqual(cycle(4), ("post", 2, 4))  # not the last live copy

    def test_own_match_agrees_with_the_mode(self):
        # Full time can land between reading the league's scores and reading
        # the team's match.
        def scoreboard(state, *others):
            own = {**_event("2026-12-26T15:00Z", EVERTON, LIVERPOOL, state, (1, 1)), "id": "77"}
            other = {**_event("2026-12-26T15:00Z", ARSENAL, MAN_CITY, *others), "id": "78"}
            return {"events": [own, other]}

        def run(slug):
            url = "http://x/eng.1/scoreboard"
            config = mock.Mock(team_id="364", league="eng.1", scoreboard_url=url,
                               local_tz=timezone.utc, ticker_json_path="unused")
            extras = {"fixtures": None, "results": None, "standings": None, "bbc_news": None,
                      "match_reports": {}, "league_months": [scoreboard("in", "in", (2, 0))]}
            now = self.KICKOFF + timedelta(minutes=115)
            with mock.patch("poller.fetch_extras", return_value=extras), \
                    mock.patch("poller.current_competition_slug", return_value=slug), \
                    mock.patch("poller.fetch_scoreboard", return_value=scoreboard("post", "in", (1, 0))), \
                    mock.patch("poller.fetch_json", return_value=None), \
                    mock.patch("poller.write_ticker_json"), \
                    mock.patch("poller.datetime", wraps=datetime) as clock:
                clock.now.return_value = now
                document = run_once(mock.Mock(), config)
            return document["mode"], {
                match["event_id"]: (match["state"], match["home_score"])
                for match in document["league_matches"]}

        self.assertEqual(run("eng.1"), ("matchday", {"77": ("post", 1), "78": ("in", 2)}))
        # A cup scoreboard has no place among the league's scores.
        self.assertEqual(run("eng.fa")[1]["77"], ("in", 1))

    def test_own_match_every_cycle_and_others_every_minute(self):
        clock = [0.0]
        cache = ExtrasCache(clock=lambda: clock[0])
        config = mock.Mock(team_id="364", league="eng.1", scoreboard_url="http://x/eng.1/scoreboard",
                           standings_url="s", bbc_team_slug=None, local_tz=timezone.utc,
                           ticker_json_path="unused")
        own = {**_event("2026-12-26T15:00Z", EVERTON, LIVERPOOL, "in", (0, 1)), "id": "77"}
        own["competitions"][0]["id"] = "77"
        other = {**_event("2026-12-26T15:00Z", ARSENAL, MAN_CITY, "in", (0, 0)), "id": "78"}
        fetched, down = [], [False]

        def fetch(session, url, params=None):
            params = params or {}
            own_match = not params or params.get("event") == "77"
            if url.endswith(("/summary", "/scoreboard")):
                fetched.append(params.get("event") or params.get("dates") or "own")
            if down[0] and own_match:
                return None
            if url.endswith("/summary"):
                return _summary([_key_event("goal", "364", "Scorer", scoring=True)])
            if url.endswith("/scoreboard"):
                return {"events": [own, other]}
            return None

        def cycle(seconds):
            clock[0] = float(seconds)
            fetched.clear()
            with mock.patch("poller.datetime", wraps=datetime) as wall:
                wall.now.return_value = self.KICKOFF + timedelta(minutes=30, seconds=seconds)
                document = run_once(mock.Mock(), config, cache)
            return document, {key: fetched.count(key) for key in ("own", "77", "78", "20261226")}

        with mock.patch("poller.fetch_json", side_effect=fetch), \
                mock.patch("poller.fetch_headlines_xml", return_value=None), \
                mock.patch("poller.write_ticker_json"):
            cycle(0)
            for seconds in (16, 32, 48):
                self.assertEqual(cycle(seconds)[1], {"own": 1, "77": 1, "78": 0, "20261226": 0})
            self.assertEqual(cycle(64)[1], {"own": 1, "77": 1, "78": 1, "20261226": 1})
            # A failed fetch doesn't drop the match, but an outage does.
            down[0] = True
            document, _ = cycle(80)
            self.assertEqual(document["mode"], "live")
            self.assertEqual(len(document["match_reports"]["77"]["events"]), 1)
            self.assertEqual(cycle(300)[0]["mode"], "idle")

    def test_next_interval(self):
        def interval(minutes, state="pre", mode="idle", fixtures=()):
            return next_interval(
                {"mode": mode, "fixtures": list(fixtures),
                 "league_matches": [{"state": state, "kickoff_utc": "2026-12-26T15:00Z"}]},
                self.KICKOFF + timedelta(minutes=minutes))
        self.assertEqual(interval(-60), 900)
        self.assertEqual(interval(-10), 600)  # wakes at kickoff
        self.assertEqual(interval(-0.5), 60)
        self.assertEqual(interval(10), 60)  # late kickoff
        self.assertEqual(interval(45), 900)  # not happening
        self.assertEqual(interval(45, "in"), 60)
        self.assertEqual(interval(120, "post"), 900)
        self.assertEqual(interval(-60, mode="live"), 15)
        self.assertEqual(interval(45, "in", mode="live"), 15)
        self.assertEqual(interval(120, "in", mode="matchday"), 60)  # own match over
        def before_own(until, **report):
            kickoff = self.KICKOFF + timedelta(minutes=until)
            return next_interval(
                {"mode": "idle", "fixtures": [{"event_id": "9", "kickoff_utc": kickoff.isoformat()}],
                 "match_reports": {"9": report} if report else {}}, self.KICKOFF)
        out, awaited = {"starters": [{}]}, {"starters": []}
        self.assertEqual(before_own(120), 900)
        self.assertEqual(before_own(95), 300)  # wakes when lineups are due
        self.assertEqual(before_own(80), 120)
        self.assertEqual(before_own(80, lineups={"home": out, "away": awaited}), 120)
        self.assertEqual(before_own(80, lineups={"home": out, "away": out}), 900)
        self.assertEqual(before_own(5, lineups={"home": out, "away": out}), 300)


class SeasonTrendsTests(unittest.TestCase):
    TABLE = [{"team_id": i, "team": n} for i, n in (("364", "Liverpool"), ("368", "Everton"), ("359", "Arsenal"))]

    @staticmethod
    def _match(event_id, day, home, away, score, completed=True):
        return {"event_id": event_id, "home_id": home, "away_id": away, "home_score": score[0],
                "away_score": score[1], "kickoff_utc": f"2026-08-{day}T15:00Z", "completed": completed,
                "is_team": "364" in (home, away)}

    def test_positions_and_totals_after_each_match(self):
        matches = [
            self._match("1", 15, "364", "368", (0, 1)),
            self._match("2", 22, "359", "364", (1, 3)),
            self._match("3", 22, "999", "364", (9, 0)),  # not in this table
        ]
        trends = club_trends(self.TABLE, matches, "364", {"1": {"for": 1.5, "against": 0.4}, "2": None})
        self.assertEqual(trends["364"], {
            # Last behind Arsenal, who hadn't played, then ahead on goals scored.
            "positions": [3, 1], "points": [0, 3], "goals_for": [0, 3], "goals_against": [1, 2],
            "expected_goals": [1.5, None], "expected_against": [0.4, None]})
        self.assertEqual(trends["368"], {
            "positions": [1], "points": [3], "goals_for": [1], "goals_against": [0]})
        self.assertEqual(club_trends(self.TABLE, [], "364", {}), {})

    def test_season_matches_joins_earlier_and_recent_months(self):
        earlier = [self._match("1", 15, "364", "368", (0, 1)), self._match("2", 16, "364", "359", (None, None), False)]
        recent = {"events": [{**_event("2026-12-26T15:00Z", EVERTON, LIVERPOOL, "in", (0, 1)), "id": "7"}]}
        extras = {"earlier_matches": earlier, "league_months": [recent]}
        self.assertEqual([m["event_id"] for m in season_matches(extras, "364")], ["1"])
        self.assertEqual(season_matches({**extras, "earlier_matches": None}, "364"), [])

    def test_match_expected_goals(self):
        def data(**stats):
            return {"splits": {"categories": [{"stats": [{"name": k, "value": v} for k, v in stats.items()]}]}}
        self.assertEqual(match_expected_goals(data(expectedGoals=2.6, expectedGoalsConceded=1.3)),
                         {"for": 2.6, "against": 1.3})
        self.assertEqual(match_expected_goals(data()), {"for": None, "against": None})
        self.assertIsNone(match_expected_goals(None))


class HeadToHeadTests(unittest.TestCase):
    def test_newest_first_without_unplayed_matches(self):
        def event(date, status, *scores):
            return {"date": date, "status": status, "competitionName": "League", "competitors": [
                {"homeAway": side, "team": team, "score": score}
                for side, team, score in zip(("home", "away"), (EVERTON, LIVERPOOL), scores)]}
        meetings = head_to_head({"seasonseries": [
            {"type": "season", "events": [event("2020-01-01T15:00Z", "post", "9", "9")]},
            {"type": "head-to-head", "events": [
                event("2025-01-01T15:00Z", "post", "0", "2"), event("2026-01-01T15:00Z", "post", "1", "1"),
                event("2026-12-30T15:00Z", "pre", "0", "0")]}]})
        self.assertEqual([(m["kickoff_utc"][:4], m["home"], m["home_score"], m["away_score"]) for m in meetings],
                         [("2026", "Everton", 1, 1), ("2025", "Everton", 0, 2)])
        self.assertEqual(head_to_head({}), [])  # cached, unlike a failure
        self.assertIsNone(head_to_head(None))

    def test_previews_only_upcoming_matches(self):
        now = datetime(2026, 12, 26, 12, tzinfo=timezone.utc)
        month = {"events": [
            {**_event("2026-12-26T15:00Z", EVERTON, LIVERPOOL, "pre", (0, 0)), "id": "7"},
            {**_event("2026-12-25T15:00Z", ARSENAL, LIVERPOOL, "post", (0, 0)), "id": "8"}]}
        self.assertEqual(previewed_matches({"league_months": [month]}, "364", now), ["7"])


class PlayerPageTests(unittest.TestCase):
    def test_stat_groups(self):
        data = {"splits": {"categories": [{"stats": [
            {"name": name, "value": value} for name, value in
            {"minutes": 180, "totalGoals": 3, "accuratePasses": 30, "totalPasses": 40, "saves": 0,
             "penaltyKickGoals": 0, "penaltyKickShots": 0}.items()]}]}}
        groups = player_stat_groups(data, goalkeeper=False)
        self.assertEqual(groups, [
            {"title": "Attack", "stats": [{"label": "Goals", "value": "3", "rate": "1.50"}]},
            {"title": "Passing", "stats": [{"label": "Passes completed", "value": "30/40", "rate": "75%"}]}])
        self.assertEqual(player_stat_groups(data, goalkeeper=True)[0]["title"], "Goalkeeping")
        self.assertEqual(player_stat_groups(None, goalkeeper=False), [])

    def test_overview(self):
        def event(event_id, date, home_id, home, away):
            return {"id": event_id, "gameDate": date, "team": {"id": "364"}, "homeTeamId": home_id,
                    "homeTeamScore": home, "awayTeamScore": away, "leagueShortName": "Cup",
                    "opponent": {"displayName": "Everton"}}
        page = player_overview({
            "statistics": {"names": ["starts", "totalGoals", "offsides"],
                           "splits": [{"displayName": "2026-27 Cup", "stats": ["2", "1", "5"]}]},
            "gameLog": {"events": {"1": event("1", "2026-12-01T15:00:00.000+00:00", "364", "2", "0"),
                                   "2": event("2", "2026-12-08T15:00:00.000+00:00", "368", "3", "1")},
                        "statistics": [{"names": ["appearances", "totalGoals"], "events": [
                            {"eventId": "1", "stats": ["Started", "1"]}, {"eventId": "2", "stats": ["Sub", "0"]},
                            {"eventId": "missing", "stats": ["Sub", "0"]}]}]}})
        self.assertEqual(page["competitions"], [{"name": "2026-27 Cup", "starts": 2, "goals": 1}])
        self.assertEqual(
            [(m["event_id"], m["home_away"], m["score"], m["role"], m["goals"]) for m in page["matches"]],
            [("2", "away", {"team": 1, "opponent": 3}, "Sub", 0),
             ("1", "home", {"team": 2, "opponent": 0}, "Started", 1)])
        self.assertEqual(player_overview({}), {"competitions": [], "matches": []})
        self.assertIsNone(player_overview(None))


class MatchRecorderTests(unittest.TestCase):
    KICKOFF = datetime(2026, 12, 30, 20, 15, tzinfo=timezone.utc)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = os.path.join(directory.name, "recordings")
        self.recorder = MatchRecorder(self.path)

    def _record(self, minutes, mode="live", recorder=None, **sections):
        now = self.KICKOFF + timedelta(minutes=minutes)
        document = {"mode": mode, "generated_at": now.isoformat(), "table": [1, 2], **sections}
        if mode == "live":
            document["live"] = {"event_id": "77"}
        (recorder or self.recorder).record(document, now)

    def _lines(self):
        with open(os.path.join(self.path, "2026-12-30-77.jsonl"), encoding="utf-8") as f:
            return [json.loads(line) for line in f.read().split("\n") if line]

    def test_records_changes_from_lineups_until_after_the_match(self):
        fixtures = [{"event_id": "77", "kickoff_utc": "2026-12-30T20:15Z"}]
        self._record(-120, "matchday", fixtures=fixtures)
        self.assertFalse(os.path.exists(self.path))
        self._record(-90, "matchday", fixtures=fixtures)
        self._record(1, fixtures=[], match_reports={"77": {"a": 1}, "78": {}})
        self._record(2, fixtures=[], match_reports={"77": {"a": 2}, "78": {}})
        self._record(3, "idle", fixtures=[])  # dropped out by mistake
        self._record(64, "idle")  # over an hour since it was on
        lines = self._lines()
        self.assertEqual([line.get("full") for line in lines], [True, None, None, None])
        self.assertEqual(lines[0]["set"]["table"], [1, 2])
        self.assertEqual(sorted(lines[2]["set"]), ["generated_at", "match_reports/77"])
        self.assertEqual(lines[3]["drop"], ["live", "match_reports/77", "match_reports/78"])

    def test_starts_afresh_after_a_restart(self):
        self._record(1)
        with open(os.path.join(self.path, "2026-12-30-77.jsonl"), "a", encoding="utf-8") as f:
            f.write('{"at":"2026-')  # the power went
        self._record(60 * 5, recorder=MatchRecorder(self.path))  # another UTC day
        with open(os.path.join(self.path, "2026-12-30-77.jsonl"), encoding="utf-8") as f:
            last = f.read().split("\n")[-2]
        self.assertTrue(json.loads(last)["full"])

    def test_deletes_only_the_oldest_recordings(self):
        os.makedirs(self.path)
        for day in range(1, RECORDINGS_KEPT + 3):
            open(os.path.join(self.path, f"2026-11-{day:02}-{day}.jsonl"), "w").close()
        open(os.path.join(self.path, "notes.txt"), "w").close()
        self._record(1)
        names = sorted(os.listdir(self.path))
        self.assertEqual(len(names), RECORDINGS_KEPT + 1)
        self.assertEqual((names[0], names[-2:]), ("2026-11-04-4.jsonl", ["2026-12-30-77.jsonl", "notes.txt"]))

    def test_a_failure_does_not_stop_the_poller(self):
        with mock.patch("builtins.open", side_effect=OSError("disk full")):
            self._record(1)
        self._record(2)
        self.assertTrue(self._lines()[0]["full"])


if __name__ == "__main__":
    unittest.main()
