package config

import (
	"testing"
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
