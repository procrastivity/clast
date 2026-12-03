package llm_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
)

// retryRig is a client with the retry sleep faked: it records each wait
// and returns at once.
type retryRig struct {
	c      *llm.Client
	mu     sync.Mutex
	sleeps []time.Duration
	events []llm.Event
}

func (r *retryRig) waits() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.sleeps...)
}

func (r *retryRig) ctx() context.Context {
	return llm.WithObserver(context.Background(), func(e llm.Event) {
		r.mu.Lock()
		r.events = append(r.events, e)
		r.mu.Unlock()
	})
}

func (r *retryRig) retryEvents() []llm.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []llm.Event
	for _, e := range r.events {
		if e.Phase == llm.PhaseRetry {
			out = append(out, e)
		}
	}
	return out
}

func (r *retryRig) count(p llm.Phase) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e.Phase == p {
			n++
		}
	}
	return n
}

// newRig builds a client against stub with extra llm config keys. Jitter
// is 0, so each backoff wait is exactly d/2.
func newRig(t *testing.T, stub *llmtest.Server, extra map[string]any) *retryRig {
	t.Helper()
	return newRigURL(t, stub.URL(), extra)
}

func newRigURL(t *testing.T, url string, extra map[string]any) *retryRig {
	t.Helper()
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	sec := map[string]any{"base_url": url, "model": "gpt-test"}
	for k, v := range extra {
		sec[k] = v
	}
	c, err := llm.NewClient(config.Config{"llm": sec})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	r := &retryRig{c: c}
	llm.SetRetryHooks(c, func(ctx context.Context, d time.Duration) error {
		r.mu.Lock()
		r.sleeps = append(r.sleeps, d)
		r.mu.Unlock()
		return ctx.Err()
	}, func(time.Duration) time.Duration { return 0 })
	return r
}

func TestRetry_FirstByteTimeoutThenSuccess(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Delay: 2 * time.Second})
	// 250ms, not less: the limit applies to attempt 2 too, and a loaded
	// -race run must not time that one out.
	r := newRig(t, stub, map[string]any{"first_byte_timeout": "250ms"})

	got, err := r.c.Complete(r.ctx(), "s", "u")
	if err != nil || got != "ok" {
		t.Fatalf("got %q, %v; want ok", got, err)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
	if w := r.waits(); len(w) != 1 || w[0] != 500*time.Millisecond {
		t.Errorf("waits = %v, want [500ms]", w)
	}
}

func TestRetry_FirstByteErrorIsTimeout(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Delay: 2 * time.Second})
	r := newRig(t, stub, map[string]any{"first_byte_timeout": "50ms", "retries": 0})

	_, err := r.c.Complete(context.Background(), "s", "u")
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("err = %v, want a net.Error with Timeout() true", err)
	}
}

func TestRetry_IdleStallThenSuccess(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"message":`))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"fine"}}]}`))
	}))
	t.Cleanup(srv.Close)
	r := newRigURL(t, srv.URL, nil)
	llm.SetTimeouts(r.c, time.Second, 100*time.Millisecond, 5*time.Second)

	got, err := r.c.Complete(r.ctx(), "s", "u")
	if err != nil || got != "fine" {
		t.Fatalf("got %q, %v; want fine", got, err)
	}
	ev := r.retryEvents()
	if len(ev) != 1 || !strings.Contains(ev[0].Err.Error(), "stalled") {
		t.Errorf("retry events = %+v, want one stall", ev)
	}
}

func TestRetry_IdleStallExhausted(t *testing.T) {
	stub := llmtest.New(t, "unused")
	stub.SetStream(chunks(3))
	stub.SetDelay(0, 500*time.Millisecond)
	r := newRig(t, stub, nil)
	llm.SetTimeouts(r.c, time.Second, 100*time.Millisecond, 5*time.Second)

	_, err := r.c.Complete(r.ctx(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "stalled") || !strings.HasSuffix(err.Error(), "(after 3 attempts)") {
		t.Fatalf("err = %v, want stalled after 3 attempts", err)
	}
}

func TestRetry_ResetThenSuccess(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Reset: true})
	r := newRig(t, stub, nil)

	got, err := r.c.Complete(r.ctx(), "s", "u")
	if err != nil || got != "ok" {
		t.Fatalf("got %q, %v; want ok", got, err)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

func TestRetry_503ThenSuccess(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Status: 503, Body: "busy"})
	r := newRig(t, stub, nil)

	got, err := r.c.Complete(r.ctx(), "s", "u")
	if err != nil || got != "ok" {
		t.Fatalf("got %q, %v; want ok", got, err)
	}
	ev := r.retryEvents()
	if len(ev) != 1 {
		t.Fatalf("retry events = %d, want 1", len(ev))
	}
	e := ev[0]
	if e.Attempt != 2 || e.Attempts != 3 || e.Delay != 500*time.Millisecond ||
		e.Err == nil || !strings.Contains(e.Err.Error(), "503") {
		t.Errorf("retry event = %+v", e)
	}
	if n := r.count(llm.PhaseStart); n != 1 {
		t.Errorf("PhaseStart count = %d, want 1", n)
	}
	if n := r.count(llm.PhaseDone); n != 1 {
		t.Errorf("PhaseDone count = %d, want 1", n)
	}
}

func TestRetry_429RetryAfterSeconds(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Status: 429, Body: "slow down", Header: http.Header{"Retry-After": {"2"}}})
	r := newRig(t, stub, nil)

	if _, err := r.c.Complete(r.ctx(), "s", "u"); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if w := r.waits(); len(w) != 1 || w[0] != 2*time.Second {
		t.Errorf("waits = %v, want exactly [2s]", w)
	}
}

func TestRetry_RetryAfterHTTPDate(t *testing.T) {
	stub := llmtest.New(t, "ok")
	when := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	stub.Script(llmtest.Reply{Status: 503, Header: http.Header{"Retry-After": {when}}})
	r := newRig(t, stub, nil)

	if _, err := r.c.Complete(r.ctx(), "s", "u"); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	w := r.waits()
	if len(w) != 1 || w[0] < 27*time.Second || w[0] > 30*time.Second {
		t.Errorf("waits = %v, want about 30s", w)
	}
}

func TestRetry_400NotRetried(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Status: 400, Body: "bad"})
	r := newRig(t, stub, nil)

	_, err := r.c.Complete(r.ctx(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "attempts") {
		t.Fatalf("err = %v, want a bare 400 error", err)
	}
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	if len(r.retryEvents()) != 0 {
		t.Error("got a PhaseRetry for a 400")
	}
}

func TestRetry_RetryAfterTooLongNotRetried(t *testing.T) {
	// 99999999999 overflows 32 bits: still too long, never "missing".
	for _, after := range []string{"120", "99999999999"} {
		t.Run(after, func(t *testing.T) {
			stub := llmtest.New(t, "ok")
			stub.Script(llmtest.Reply{Status: 429, Body: "later", Header: http.Header{"Retry-After": {after}}})
			r := newRig(t, stub, nil)

			_, err := r.c.Complete(r.ctx(), "s", "u")
			if err == nil || !strings.Contains(err.Error(), "429") {
				t.Fatalf("err = %v, want the 429 error", err)
			}
			if n := len(stub.Requests()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
			if len(r.waits()) != 0 {
				t.Errorf("waits = %v, want none", r.waits())
			}
		})
	}
}

func TestRetry_Exhausted(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Fail(503, "down")
	r := newRig(t, stub, nil)

	_, err := r.c.Complete(r.ctx(), "s", "u")
	if err == nil || !strings.HasSuffix(err.Error(), "down (after 3 attempts)") {
		t.Fatalf("err = %v, want suffix %q", err, "(after 3 attempts)")
	}
	if n := len(stub.Requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
	if n := len(r.retryEvents()); n != 2 {
		t.Errorf("retry events = %d, want 2", n)
	}
	if n := r.count(llm.PhaseDone); n != 0 {
		t.Errorf("PhaseDone on failure: %d", n)
	}
}

func TestRetry_ZeroRetriesOneAttempt(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Fail(503, "down")
	r := newRig(t, stub, map[string]any{"retries": 0})

	_, err := r.c.Complete(r.ctx(), "s", "u")
	if err == nil || strings.Contains(err.Error(), "attempts") {
		t.Fatalf("err = %v, want the bare error", err)
	}
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestRetry_BackoffScheduleAndCap(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Fail(500, "x")
	r := newRig(t, stub, map[string]any{"retries": 7})

	if _, err := r.c.Complete(context.Background(), "s", "u"); err == nil {
		t.Fatal("want error")
	}
	want := []time.Duration{
		500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
		8 * time.Second, 15 * time.Second, 15 * time.Second,
	}
	got := r.waits()
	if len(got) != len(want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("wait %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestRetry_JitterAddsToHalf(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Script(llmtest.Reply{Status: 503})
	r := newRig(t, stub, nil)
	var asked time.Duration
	llm.SetRetryHooks(r.c, nil, func(n time.Duration) time.Duration { asked = n; return n - 1 })

	if _, err := r.c.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if asked != 500*time.Millisecond {
		t.Errorf("jitter range = %v, want 500ms", asked)
	}
	if w := r.waits(); len(w) != 1 || w[0] != time.Second-1 {
		t.Errorf("waits = %v, want [999.999999ms]", w)
	}
}

func TestRetry_CancelDuringWaitReturnsAtOnce(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Fail(503, "down")
	t.Setenv("CLAST_LLM_API_KEY", "k")
	c, err := llm.NewClient(config.Config{"llm": map[string]any{"base_url": stub.URL(), "model": "m"}})
	if err != nil {
		t.Fatal(err)
	}
	// Real sleep, real backoff (at least 500ms): the cancel must cut it.
	ctx, cancel := context.WithCancel(context.Background())
	ctx = llm.WithObserver(ctx, func(e llm.Event) {
		if e.Phase == llm.PhaseRetry {
			time.AfterFunc(30*time.Millisecond, cancel)
		}
	})
	start := time.Now()
	_, err = c.Complete(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Errorf("took %v, want well under the 500ms minimum wait", d)
	}
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestRetry_ParentCancelDuringRequestNotRetried(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.SetDelay(2*time.Second, 0)
	r := newRig(t, stub, nil)
	ctx, cancel := context.WithCancel(r.ctx())
	time.AfterFunc(50*time.Millisecond, cancel)

	_, err := r.c.Complete(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(r.waits()) != 0 || len(r.retryEvents()) != 0 {
		t.Error("a parent cancel was treated as transient")
	}
}

func TestRetry_MaxDurationNotRetried(t *testing.T) {
	stub := llmtest.New(t, "unused")
	stub.SetStream(chunks(40))
	stub.SetDelay(0, 20*time.Millisecond)
	r := newRig(t, stub, nil)
	llm.SetTimeouts(r.c, time.Second, 500*time.Millisecond, 150*time.Millisecond)

	_, err := r.c.Complete(r.ctx(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "exceeded 150ms") || strings.Contains(err.Error(), "attempts") {
		t.Fatalf("err = %v, want one exceeded attempt", err)
	}
	if len(r.waits()) != 0 {
		t.Error("MaxDuration was retried")
	}
}

func TestRetry_SSEErrorEventNotRetried(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.SetStreamRaw([]string{`data: {"error":{"message":"nope"}}`, ""})
	r := newRig(t, stub, nil)

	if _, err := r.c.Complete(r.ctx(), "s", "u"); err == nil {
		t.Fatal("want error")
	}
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestNewClient_RetryConfig(t *testing.T) {
	t.Setenv("CLAST_LLM_API_KEY", "k")
	mk := func(extra map[string]any) error {
		sec := map[string]any{"base_url": "http://x", "model": "m"}
		for k, v := range extra {
			sec[k] = v
		}
		_, err := llm.NewClient(config.Config{"llm": sec})
		return err
	}
	for name, extra := range map[string]map[string]any{
		"int":        {"retries": 3},
		"int64":      {"retries": int64(3)},
		"uint64":     {"retries": uint64(3)},
		"zero":       {"retries": 0},
		"null":       {"retries": nil, "first_byte_timeout": nil},
		"duration":   {"first_byte_timeout": "1m30s"},
		"both unset": nil,
	} {
		if err := mk(extra); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, tc := range []struct {
		name  string
		extra map[string]any
		key   string
	}{
		{"negative", map[string]any{"retries": -1}, "llm.retries"},
		{"string", map[string]any{"retries": "3"}, "llm.retries"},
		{"float", map[string]any{"retries": 1.5}, "llm.retries"},
		{"bool", map[string]any{"retries": true}, "llm.retries"},
		{"fbt int", map[string]any{"first_byte_timeout": 30}, "llm.first_byte_timeout"},
		{"fbt bad", map[string]any{"first_byte_timeout": "soon"}, "llm.first_byte_timeout"},
		{"fbt zero", map[string]any{"first_byte_timeout": "0s"}, "llm.first_byte_timeout"},
		{"fbt negative", map[string]any{"first_byte_timeout": "-5s"}, "llm.first_byte_timeout"},
	} {
		err := mk(tc.extra)
		if err == nil || !strings.Contains(err.Error(), strconv.Quote(tc.key)) {
			t.Errorf("%s: err = %v, want an error naming %s", tc.name, err, tc.key)
		}
	}
}

func TestNewClient_DefaultRetriesIsTwo(t *testing.T) {
	stub := llmtest.New(t, "ok")
	stub.Fail(503, "down")
	r := newRig(t, stub, nil) // no llm.retries key
	if _, err := r.c.Complete(context.Background(), "s", "u"); err == nil {
		t.Fatal("want error")
	}
	if n := len(stub.Requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}
