package ticker

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Fetch retrieves and decodes ticker.json from url. No auth, no retries: the
// interactive UI refetches on its own schedule, and one-shot mode just
// surfaces the error.
func Fetch(url string, timeout time.Duration) (*Document, error) {
	client := &http.Client{Timeout: timeout}

	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s: unexpected status %s", url, resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response from %s: %w", url, err)
	}

	var doc Document
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("decoding ticker.json from %s: %w", url, err)
	}

	doc.fillFromIdle()
	return &doc, nil
}
