package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mikelawton/team-ticker-view/internal/ticker"
)

// staleAfter flags the page as stale once ticker.json is older than this.
// The backend's slowest poll interval is 15m (idle mode) — see
// POLL_INTERVAL_BY_MODE in poller.py — so anything past ~2x that plus
// margin means the poller likely isn't running, not just between cycles.
const staleAfter = 35 * time.Minute

// pageWidth is the layout width of the one-shot page, which can't assume a
// terminal to measure.
const pageWidth = 80

// timeLayouts covers the two timestamp shapes poller.py emits: with seconds
// (generated_at, published) and without (kickoff_utc, "2026-08-29T11:30Z").
var timeLayouts = []string{time.RFC3339, "2006-01-02T15:04Z"}

func parseUTC(s string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Render renders ticker.json as a single page of text, for pipes and `watch`.
func Render(doc *ticker.Document) string {
	now := time.Now()
	sections := [][]string{
		{banner(doc)},
		hero(doc, now, pageWidth),
		section(tableTitle(doc, "Table"), tableLines(doc.Table(), pageWidth, -1)),
		section("Fixtures", fixtureLines(limit(doc.Fixtures, 5), pageWidth, nil)),
		section("Results", resultLines(limit(doc.Results, 5), pageWidth)),
		section("News", headlineLines(limit(teamFirst(doc.News), 12), pageWidth, now)),
		{footer(doc.GeneratedAt)},
	}
	return strings.Join(joinSections(sections...), "\n") + "\n"
}

// section puts a heading above lines, or returns nil if there are none.
func section(title string, lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	return append([]string{headingStyle.Render(title)}, lines...)
}

// joinSections concatenates the non-empty sections, a blank line between each.
func joinSections(sections ...[]string) []string {
	var lines []string
	for _, s := range sections {
		if len(s) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, s...)
	}
	return lines
}

// teamFirst moves the team's stories ahead of general news, for summaries too
// short to show everything. Each group keeps its order.
func teamFirst(news []ticker.NewsItem) []ticker.NewsItem {
	var team, general []ticker.NewsItem
	for _, item := range news {
		if item.IsTeam {
			team = append(team, item)
		} else {
			general = append(general, item)
		}
	}
	return append(team, general...)
}

func limit[T any](items []T, n int) []T {
	return items[:min(n, len(items))]
}

func banner(doc *ticker.Document) string {
	name := "TEAM TICKER"
	if doc.Team != "" {
		name = strings.ToUpper(doc.Team)
	}
	switch doc.Mode {
	case "live":
		return bannerStyle.Foreground(liveColor).Render(name + "  ● LIVE")
	case "matchday":
		return bannerStyle.Foreground(matchdayColor).Render(name + "  ○ MATCHDAY")
	default:
		return bannerStyle.Foreground(idleColor).Render(name)
	}
}

func footer(generatedAt string) string {
	t, ok := parseUTC(generatedAt)
	if !ok {
		return dimStyle.Render("updated: unknown")
	}

	age := time.Since(t)
	line := "updated " + roundDuration(age)
	if age > staleAfter {
		return warnStyle.Render(line + " — poller may be stuck")
	}
	return dimStyle.Render(line)
}

func roundDuration(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%dm ago", int(d.Hours()), int(d.Minutes())%60)
}
