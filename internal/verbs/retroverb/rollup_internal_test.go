package retroverb

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
)

// TestRollupStatsLine pins --verbose's roll-up line for a window of
// several days and for a single day (no window pass).
func TestRollupStatsLine(t *testing.T) {
	s := RollupStats{DigestHits: 2, DigestRequests: 1, DigestSkipped: 4, RollupHits: 1}
	if got, want := rollupStatsLine(7, false, s),
		"retro: roll-up: 7 day digest(s) (2 cache hit(s), 1 request(s), 4 skipped), window pass 1 cache hit(s), 0 request(s)"; got != want {
		t.Errorf("multi-day line = %q, want %q", got, want)
	}
	if got, want := rollupStatsLine(1, true, RollupStats{DigestSkipped: 1}),
		"retro: roll-up: 1 day digest(s) (0 cache hit(s), 0 request(s), 1 skipped), window pass skipped (single day)"; got != want {
		t.Errorf("single-day line = %q, want %q", got, want)
	}
	failed := RollupStats{DigestFailed: []DigestFailure{{}}, RollupFailed: errors.New("x")}
	if got, want := rollupStatsLine(2, false, failed),
		"retro: roll-up: 2 day digest(s) (0 cache hit(s), 0 request(s), 0 skipped, 1 failed), window pass 0 cache hit(s), 0 request(s), 1 failed"; got != want {
		t.Errorf("failed line = %q, want %q", got, want)
	}
}

// TestRetryObserver pins the --verbose retry line and that only
// PhaseRetry produces one.
func TestRetryObserver(t *testing.T) {
	var lines []string
	obs := retryObserver(func(l string) { lines = append(lines, l) }, "session claude-abc12345")
	obs(llm.Event{Phase: llm.PhaseStart})
	obs(llm.Event{Phase: llm.PhaseDone})
	if len(lines) != 0 {
		t.Fatalf("lines = %q, want none for non-retry phases", lines)
	}
	obs(llm.Event{Phase: llm.PhaseRetry, Attempt: 2, Attempts: 3, Delay: 3940 * time.Millisecond, Err: errors.New("http2: timeout awaiting response headers")})
	want := "retro: retrying session claude-abc12345, attempt 2/3 in 4s: http2: timeout awaiting response headers"
	if len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

// TestWithRetryLabel_ExtraObserver passes every event to the extra
// observer and still logs the retry.
func TestWithRetryLabel_ExtraObserver(t *testing.T) {
	var lines []string
	ctx := WithRetryLog(context.Background(), func(l string) { lines = append(lines, l) })
	var phases []llm.Phase
	extra := func(e llm.Event) { phases = append(phases, e.Phase) }

	t.Setenv(llm.APIKeyEnvVar, "sk-test-key")
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Status: 503, Body: "busy", Header: http.Header{"Retry-After": {"0"}}})
	client, err := llm.NewClient(config.Config{"llm": map[string]any{"base_url": stub.URL(), "model": "m", "retries": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Complete(withRetryLabel(ctx, "window pass", extra, nil), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "retro: retrying window pass, attempt 2/2") {
		t.Errorf("lines = %q, want one window-pass retry line", lines)
	}
	if len(phases) == 0 || phases[0] != llm.PhaseStart || phases[len(phases)-1] != llm.PhaseDone {
		t.Errorf("extra observer phases = %v, want start ... done", phases)
	}
}

// TestWithRetryLabel_NoLogger leaves the context alone.
func TestWithRetryLabel_NoLogger(t *testing.T) {
	ctx := context.Background()
	if got := withRetryLabel(ctx, "x"); got != ctx {
		t.Error("withRetryLabel changed a context with no logger")
	}
}
