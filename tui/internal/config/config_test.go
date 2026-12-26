package config

import (
	"slices"
	"testing"
	"time"
)

func TestSaveAndLoadURL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	url, err := LoadURL()
	if err != nil {
		t.Fatalf("LoadURL (before save): %v", err)
	}
	if url != "" {
		t.Fatalf("LoadURL (before save) = %q, want empty", url)
	}

	if err := SaveURL("http://lfc-ticker.home/ticker.json"); err != nil {
		t.Fatalf("SaveURL: %v", err)
	}

	url, err = LoadURL()
	if err != nil {
		t.Fatalf("LoadURL (after save): %v", err)
	}
	if url != "http://lfc-ticker.home/ticker.json" {
		t.Errorf("LoadURL = %q, want the saved URL", url)
	}
}

func TestLoadURL_MissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	url, err := LoadURL()
	if err != nil {
		t.Fatalf("LoadURL: %v", err)
	}
	if url != "" {
		t.Errorf("LoadURL = %q, want empty for missing config", url)
	}
}

func TestAlertDelay(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if delay, err := LoadAlertDelay(); err != nil || delay != 0 {
		t.Errorf("unset: %v, %v", delay, err)
	}
	if err := SaveAlertDelay(45 * time.Second); err != nil {
		t.Fatal(err)
	}
	if delay, err := LoadAlertDelay(); err != nil || delay != 45*time.Second {
		t.Errorf("after saving 45s: %v, %v", delay, err)
	}
	for _, bad := range []string{"soon", "-5", "99999"} {
		if err := save("ALERT_DELAY", bad); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadAlertDelay(); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAlertsSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	check := func(want bool) {
		t.Helper()
		if on, err := LoadAlerts(); err != nil || on != want {
			t.Errorf("LoadAlerts = %v, %v; want %v", on, err, want)
		}
	}
	check(true) // on by default
	for _, on := range []bool{false, true, false} {
		if err := SaveAlerts(on); err != nil {
			t.Fatal(err)
		}
		check(on)
	}
	if ids, err := LoadMuted(); err != nil || len(ids) != 0 {
		t.Errorf("LoadMuted = %q, %v; want none", ids, err)
	}
	for _, want := range [][]string{{"50"}, {"50", "60"}, nil} {
		if err := SaveMuted(want); err != nil {
			t.Fatal(err)
		}
		if ids, err := LoadMuted(); err != nil || !slices.Equal(ids, want) {
			t.Errorf("LoadMuted = %q, %v; want %q", ids, err, want)
		}
	}
	// Each setting survives the other being saved.
	if err := SaveURL("http://example.com/a.json"); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := SaveAlerts(true); err != nil {
		t.Fatal(err)
	}
	if url, _ := LoadURL(); url != "http://example.com/a.json" {
		t.Errorf("URL = %q after saving alerts", url)
	}
}
