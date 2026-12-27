// team-ticker-view is a terminal client for a running team-ticker backend's
// ticker.json: an interactive, self-refreshing UI by default, or a single
// printed page with -once or when stdout isn't a terminal.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/mikelawton/team-ticker-view/internal/config"
	"github.com/mikelawton/team-ticker-view/internal/ticker"
	"github.com/mikelawton/team-ticker-view/internal/ui"
)

const version = "0.15.0"

func main() {
	var (
		urlFlag = flag.String("url", "", "URL of ticker.json — overrides any saved setting, just for this run")
		setURL  = flag.String("set-url", "", "save this URL as the default and exit (no fetch)")
		timeout = flag.Duration("timeout", 5*time.Second, "HTTP request timeout")
		once    = flag.Bool("once", false, "print one page and exit instead of starting the interactive UI")
		showVer = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println(version)
		return
	}

	if *setURL != "" {
		if err := config.SaveURL(*setURL); err != nil {
			fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
			os.Exit(1)
		}
		path, _ := config.Path()
		fmt.Printf("Saved %s to %s\n", *setURL, path)
		return
	}

	url, err := resolveURL(*urlFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
		os.Exit(1)
	}

	fetch := func() (*ticker.Document, error) { return ticker.Fetch(url, *timeout) }

	if !*once && term.IsTerminal(os.Stdout.Fd()) && term.IsTerminal(os.Stdin.Fd()) {
		alerts, err := config.LoadAlerts()
		if err != nil {
			fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
			os.Exit(1)
		}
		muted, err := config.LoadMuted()
		if err != nil {
			fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
			os.Exit(1)
		}
		delay, err := config.LoadAlertDelay()
		if err != nil {
			fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
			os.Exit(1)
		}
		settings := ui.AlertSettings{
			On: alerts, SaveOn: config.SaveAlerts,
			Delay: delay, SaveDelay: config.SaveAlertDelay,
			Muted: muted, SaveMuted: config.SaveMuted,
		}
		if err := ui.Run(version, fetch, settings); err != nil {
			fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
			os.Exit(1)
		}
		return
	}

	doc, err := fetch()
	if err != nil {
		fmt.Fprintln(os.Stderr, "team-ticker-view:", err)
		os.Exit(1)
	}

	fmt.Print(ui.Render(doc))
}

// resolveURL picks the ticker.json URL in order: the -url flag, then
// TICKER_URL in the environment, then the saved setting
// (~/.config/team-ticker-view/env). If none of those are set, it prompts
// once on stdin and saves the answer via config.SaveURL so future runs
// don't need to repeat it — mirrors nyt-term's first-run API key prompt.
func resolveURL(flagURL string) (string, error) {
	if flagURL != "" {
		return flagURL, nil
	}
	if envURL := os.Getenv("TICKER_URL"); envURL != "" {
		return envURL, nil
	}

	savedURL, err := config.LoadURL()
	if err != nil {
		return "", err
	}
	if savedURL != "" {
		return savedURL, nil
	}

	return promptForURL()
}

func promptForURL() (string, error) {
	fmt.Fprint(os.Stderr, "No ticker.json URL configured.\nEnter one now (e.g. http://lfc-ticker.home/ticker.json): ")

	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("reading URL from stdin: %w", err)
	}
	url := strings.TrimSpace(input)
	if url == "" {
		return "", fmt.Errorf("no URL given — pass -url, set TICKER_URL, or run with -set-url <url>")
	}

	if err := config.SaveURL(url); err != nil {
		return "", err
	}
	path, _ := config.Path()
	fmt.Fprintf(os.Stderr, "Saved to %s — future runs won't ask again.\n\n", path)

	return url, nil
}
