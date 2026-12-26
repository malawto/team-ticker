// Package config persists team-ticker-view's settings across runs, the
// same way nyt-term persists its API key: a small file under ~/.config,
// owner-only permissions, no encryption (there's nothing secret in a
// ticker.json URL — this is just to keep the two sibling projects
// consistent).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Path is where settings are read from and written to:
// ~/.config/team-ticker-view/env, one KEY=value per line:
// TICKER_URL, ALERTS (on or off), ALERT_DELAY (seconds), and
// MUTED_MATCHES (event ids).
func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine home directory: %w", err)
	}
	return filepath.Join(home, ".config", "team-ticker-view", "env"), nil
}

// LoadURL is the saved ticker.json URL, or "" if there is none yet — that's
// the normal state before first run.
func LoadURL() (string, error) { return load("TICKER_URL") }

// SaveURL remembers url, creating the containing directory if needed.
func SaveURL(url string) error { return save("TICKER_URL", url) }

// LoadAlerts is whether match alerts are on, which they are unless turned off.
func LoadAlerts() (bool, error) {
	value, err := load("ALERTS")
	return value != "off", err
}

// SaveAlerts remembers whether match alerts are on.
func SaveAlerts(on bool) error {
	if on {
		return save("ALERTS", "on")
	}
	return save("ALERTS", "off")
}

// LoadAlertDelay is how long match alerts are held back; zero unless set.
func LoadAlertDelay() (time.Duration, error) {
	value, err := load("ALERT_DELAY")
	if err != nil || value == "" {
		return 0, err
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 || seconds > 3600 {
		return 0, fmt.Errorf("ALERT_DELAY is %q in the settings file; it should be a number of seconds up to 3600", value)
	}
	return time.Duration(seconds) * time.Second, nil
}

// SaveAlertDelay remembers how long to hold match alerts back.
func SaveAlertDelay(delay time.Duration) error {
	return save("ALERT_DELAY", fmt.Sprint(int(delay.Seconds())))
}

// LoadMuted is the event ids of the matches whose alerts are off.
func LoadMuted() ([]string, error) {
	value, err := load("MUTED_MATCHES")
	return strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' }), err
}

// SaveMuted remembers the matches whose alerts are off.
func SaveMuted(ids []string) error { return save("MUTED_MATCHES", strings.Join(ids, ",")) }

// readLines is the settings file's non-empty lines; none if it doesn't exist.
func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func load(key string) (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	lines, err := readLines(path)
	if err != nil {
		return "", err
	}
	for _, line := range lines {
		if value, ok := strings.CutPrefix(line, key+"="); ok {
			return strings.Trim(value, `"'`), nil
		}
	}
	return "", nil
}

// save sets one key, keeping the file's other lines.
func save(key, value string) error {
	path, err := Path()
	if err != nil {
		return err
	}
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, key+"=") })
	lines = append(lines, key+"="+value)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
