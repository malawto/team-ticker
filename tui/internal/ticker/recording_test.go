package ticker

import (
	"strings"
	"testing"
	"time"
)

const testRecording = `
{"at":"2026-12-30T20:15:00Z","full":true,"set":{"mode":"live","live":{"clock":"1'"},"team":"Liverpool","match_reports/77":{"venue":"Villa Park"},"match_reports/78":{}}}
{"at":"2026-12-30T20:15:15Z","set":{"live":{"clock":"2'"}},"drop":["match_reports/78"]}
{"at":"2026-12-30T20:15:30Z","se
{"at":"2026-12-30T20:15:45Z","set":{"live":{"clock":"builds on a lost line"}}}

{"at":"2026-12-30T20:20:00Z","full":true,"set":{"mode":"idle"}}
`

func TestRecording(t *testing.T) {
	r, err := ReadRecording(strings.NewReader(testRecording))
	if err != nil {
		t.Fatal(err)
	}
	at := func(seconds int) *Document {
		t.Helper()
		doc, err := r.At(r.Start().Add(time.Duration(seconds) * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if d := at(-5); d.Live == nil || d.Live.Clock != "1'" || len(d.MatchReports) != 2 {
		t.Errorf("before the start: %+v", d)
	}
	if d := at(20); d.Live.Clock != "2'" || d.Team != "Liverpool" || len(d.MatchReports) != 1 || d.MatchReports["77"].Venue != "Villa Park" {
		t.Errorf("after a change: %+v", d)
	}
	if d := at(60); d.Live.Clock != "2'" {
		t.Errorf("a line after a broken one was used: %+v", d.Live)
	}
	if d := at(3600); d.Mode != "idle" || d.Live != nil || d.Team != "" {
		t.Errorf("after a fresh start: %+v", d)
	}
	if d := at(1); d.Live == nil || d.Live.Clock != "1'" { // and back
		t.Errorf("going back: %+v", d)
	}
	if got := r.End().Sub(r.Start()); got != 5*time.Minute {
		t.Errorf("length %s", got)
	}
	if _, err := ReadRecording(strings.NewReader("<html>\n")); err == nil {
		t.Error("read something that isn't a recording")
	}
}
