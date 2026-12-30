package ticker

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"
)

// Recording is a match recorded by the backend: every document it wrote, as
// the changes from one to the next. See MatchRecorder in poller.py.
type Recording struct {
	steps []recordedStep

	// Where At last got to, as it's mostly asked for ever later times.
	next     int
	sections map[string]json.RawMessage
	doc      *Document
}

type recordedStep struct {
	At   time.Time                  `json:"at"`
	Full bool                       `json:"full"`
	Set  map[string]json.RawMessage `json:"set"`
	Drop []string                   `json:"drop"`
}

// OpenRecording reads a recording from a file or a web address.
func OpenRecording(from string, timeout time.Duration) (*Recording, error) {
	if !strings.HasPrefix(from, "http://") && !strings.HasPrefix(from, "https://") {
		f, err := os.Open(from)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return ReadRecording(f)
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(from)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", from, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s: unexpected status %s", from, resp.Status)
	}
	return ReadRecording(resp.Body)
}

// ReadRecording skips a line cut short, as by a power cut, and any after it
// that build on it.
func ReadRecording(r io.Reader) (*Recording, error) {
	rec := &Recording{}
	broken := true // nothing to build on until the first full line
	lines := bufio.NewReader(r)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			var step recordedStep
			if json.Unmarshal(line, &step) != nil || step.At.IsZero() {
				broken = true
			} else if step.Full || !broken {
				broken = false
				rec.steps = append(rec.steps, step)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(rec.steps) == 0 {
		return nil, errors.New("not a match recording, or an empty one")
	}
	return rec, nil
}

// Start and End are when the first and last documents were generated.
func (r *Recording) Start() time.Time { return r.steps[0].At }
func (r *Recording) End() time.Time   { return r.steps[len(r.steps)-1].At }

// At is the document as it was at a time, or the first one before that.
func (r *Recording) At(t time.Time) (*Document, error) {
	if r.next > 0 && t.Before(r.steps[r.next-1].At) {
		r.next, r.doc = 0, nil
	}
	for r.next == 0 || (r.next < len(r.steps) && !r.steps[r.next].At.After(t)) {
		step := r.steps[r.next]
		if step.Full || r.next == 0 {
			r.sections = map[string]json.RawMessage{}
		}
		maps.Copy(r.sections, step.Set)
		for _, name := range step.Drop {
			delete(r.sections, name)
		}
		r.next++
		r.doc = nil
	}
	if r.doc != nil {
		return r.doc, nil
	}

	// Put "match_reports/123" and the like back inside their sections.
	whole := map[string]any{}
	for name, value := range r.sections {
		section, key, split := strings.Cut(name, "/")
		if !split {
			whole[name] = value
			continue
		}
		parts, ok := whole[section].(map[string]json.RawMessage)
		if !ok {
			parts = map[string]json.RawMessage{}
			whole[section] = parts
		}
		parts[key] = value
	}
	text, err := json.Marshal(whole)
	if err != nil {
		return nil, err
	}
	var doc Document
	if err := json.Unmarshal(text, &doc); err != nil {
		return nil, fmt.Errorf("decoding the recording: %w", err)
	}
	doc.fillFromIdle()
	r.doc = &doc
	return r.doc, nil
}
