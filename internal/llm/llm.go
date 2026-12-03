// Package llm is the shared OpenAI-compatible chat-completions client the
// wake/brief/retro verb forms speak to the configured LLM endpoint
// (SURFACE V12): one call shape — a system/user prompt pair in, the
// assistant's reply text out. No provider abstraction (V12 rejected a
// second provider until one actually exists), no options struct beyond
// what the three verbs need. A transient failure is retried a bounded
// number of times with backoff (see Complete). By default the reply is read as
// server-sent events (SSE) with a JSON fallback, and a context Observer
// (WithObserver) reports the call's phases to a verb.
package llm

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"mime"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/config"
)

// APIKeyEnvVar is the one secret env var V31/D8 names — the client reads
// no other credential source.
const APIKeyEnvVar = "CLAST_LLM_API_KEY"

// configKey is the tool-config section V31 carries the endpoint under.
const configKey = "llm"

// DefaultRetries is the llm.retries default: at most three attempts.
const DefaultRetries = 2

// maxRetryAfter is the longest Retry-After wait Complete honors. A longer
// one means the endpoint is out for a while, so Complete returns the error.
const maxRetryAfter = 60 * time.Second

// Backoff bounds: the wait before attempt n is baseBackoff * 2^(n-2),
// capped at maxBackoff.
const (
	baseBackoff = time.Second
	maxBackoff  = 30 * time.Second
)

// FirstByteTimeout bounds the wait from sending the request to receiving
// the response headers. It is the llm.first_byte_timeout default. 30s: a model may think a while before it answers,
// but an endpoint silent for this long is down or unreachable.
const FirstByteTimeout = 30 * time.Second

// IdleTimeout bounds the silence between two reads of the response body.
// A long stream is never cut while data keeps arriving; a stream that goes
// quiet for this long fails as stalled.
const IdleTimeout = 30 * time.Second

// MaxDuration bounds one attempt of a Complete call end-to-end (connect
// through response body fully read), a backstop against a stream that
// trickles forever. A call that retries can take longer in total.
const MaxDuration = 5 * time.Minute

// errStalled is the per-call cancel cause the idle timer sets.
var errStalled = errors.New("stalled")

// chatCompletionsPath is the one endpoint path V12 names, joined onto
// llm.base_url.
const chatCompletionsPath = "/chat/completions"

// Client speaks one endpoint: POST {llm.base_url}/chat/completions in the
// OpenAI chat-completions request/response shape, authenticated by
// CLAST_LLM_API_KEY as a bearer token.
type Client struct {
	baseURL string
	model   string
	apiKey  string
	stream  bool
	http    *http.Client

	firstByte time.Duration
	idle      time.Duration
	max       time.Duration
	retries   int

	// sleep waits d or until ctx ends; jitter returns a value in [0, n).
	// Tests replace both so no test waits out a real backoff.
	sleep  func(ctx context.Context, d time.Duration) error
	jitter func(n time.Duration) time.Duration
}

// NewClient resolves llm.base_url and llm.model from cfg (SURFACE V31)
// and CLAST_LLM_API_KEY from the environment, and constructs a Client
// ready to call Complete. It returns a clasterr.Error when a
// prerequisite is missing, so callers get a clear, code-bearing failure
// rather than a runtime surprise on the first Complete call:
//   - "validation.llm-not-configured" — llm.base_url and/or llm.model
//     are empty or absent in the resolved config.
//   - "validation.llm-api-key-missing" — CLAST_LLM_API_KEY is unset or
//     empty in the environment.
//
// llm.retries (default 2) and llm.first_byte_timeout (default 30s) are
// optional.
//
// A malformed llm config section (wrong YAML type) is a plain error, not
// a clasterr.Error — the same posture journal.ConfiguredCutoff and
// query.ConfiguredSince use for a config-shape defect; callers that want
// it surfaced as clasterr wrap it themselves (the "validation.config"
// pattern config.Load callers already use).
func NewClient(cfg config.Config) (*Client, error) {
	baseURL, model, err := llmConfigValues(cfg)
	if err != nil {
		return nil, err
	}

	var missing []string
	if baseURL == "" {
		missing = append(missing, "llm.base_url")
	}
	if model == "" {
		missing = append(missing, "llm.model")
	}
	if len(missing) > 0 {
		return nil, clasterr.New("validation.llm-not-configured",
			fmt.Sprintf("llm endpoint not configured: set %s in config.yaml", strings.Join(missing, " and ")))
	}

	stream, err := streamEnabled(cfg)
	if err != nil {
		return nil, err
	}

	retries, firstByte, err := retryConfig(cfg)
	if err != nil {
		return nil, err
	}

	apiKey := os.Getenv(APIKeyEnvVar)
	if apiKey == "" {
		return nil, clasterr.New("validation.llm-api-key-missing",
			fmt.Sprintf("%s is not set", APIKeyEnvVar))
	}

	c := &Client{
		baseURL:   strings.TrimSuffix(baseURL, "/"),
		model:     model,
		apiKey:    apiKey,
		stream:    stream,
		firstByte: firstByte,
		idle:      IdleTimeout,
		max:       MaxDuration,
		retries:   retries,
		sleep:     sleepCtx,
		jitter:    func(n time.Duration) time.Duration { return rand.N(n) },
	}
	c.buildHTTP()
	return c, nil
}

// buildHTTP (re)creates the http client with a transport whose
// ResponseHeaderTimeout is the first-byte limit. There is no
// http.Client.Timeout: it would cut a long stream mid-body.
func (c *Client) buildHTTP() {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = c.firstByte
	c.http = &http.Client{Transport: tr}
}

// idleReader wraps a response body and resets timer on every Read that
// returns data.
type idleReader struct {
	rc    io.ReadCloser
	timer *time.Timer
	idle  time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	if n > 0 {
		r.timer.Reset(r.idle)
	}
	return n, err
}

func (r *idleReader) Close() error { return r.rc.Close() }

// Model returns the resolved llm.model this Client was constructed with
// (SURFACE V31) — exported for a caller that needs the model string itself
// as a fact, not just to send it (llm-verbs seal sweep, F5: retro's cache
// fingerprint mixes this in so a changed model never serves a stale-model
// summary).
func (c *Client) Model() string {
	return c.model
}

// ConfiguredModel returns cfg's llm.model, "" when unset, without
// requiring llm.base_url or CLAST_LLM_API_KEY: for a caller that only
// reads what an earlier LLM call cached (analyze keys retro's summary
// cache by model) and so must not need a callable endpoint. It resolves
// the model exactly as NewClient does.
func ConfiguredModel(cfg config.Config) (string, error) {
	_, model, err := llmConfigValues(cfg)
	return model, err
}

// llmConfigValues reads cfg's "llm" section and returns its base_url and
// model strings, "" when the section, or a given key within it, is
// absent — NewClient's presence check turns that into
// validation.llm-not-configured. A present-but-wrong-shaped section or
// key (not a mapping, not a string) is a plain error naming the key and
// the offending Go type, mirroring capture.autoDismissNoop's own
// yaml.v3-decode-shape handling (nested mappings decode as either
// map[string]any or config.Config depending on caller, both accepted).
func llmConfigValues(cfg config.Config) (baseURL, model string, err error) {
	section, err := llmSection(cfg)
	if err != nil || section == nil {
		return "", "", err
	}
	baseURL, err = stringField(section, "base_url")
	if err != nil {
		return "", "", err
	}
	model, err = stringField(section, "model")
	if err != nil {
		return "", "", err
	}
	return baseURL, model, nil
}

// llmSection returns cfg's "llm" mapping, nil when absent.
func llmSection(cfg config.Config) (map[string]any, error) {
	raw, present := cfg[configKey]
	if !present || raw == nil {
		return nil, nil
	}
	switch m := raw.(type) {
	case map[string]any:
		return m, nil
	case config.Config:
		return m, nil
	default:
		return nil, fmt.Errorf("llm: config key %q must be a mapping, got %T", configKey, raw)
	}
}

// streamEnabled reads llm.stream: absent or null means true (send
// "stream": true and read SSE); a non-bool is a plain error.
func streamEnabled(cfg config.Config) (bool, error) {
	section, err := llmSection(cfg)
	if err != nil || section == nil {
		return true, err
	}
	v, present := section["stream"]
	if !present || v == nil {
		return true, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("llm: config key %q must be a bool, got %T", configKey+".stream", v)
	}
	return b, nil
}

// retryConfig reads llm.retries (an int >= 0, default DefaultRetries) and
// llm.first_byte_timeout (a Go duration string > 0, default
// FirstByteTimeout). A wrong type or value is a plain error naming the key.
func retryConfig(cfg config.Config) (retries int, firstByte time.Duration, err error) {
	retries, firstByte = DefaultRetries, FirstByteTimeout
	section, err := llmSection(cfg)
	if err != nil || section == nil {
		return retries, firstByte, err
	}
	if v, present := section["retries"]; present && v != nil {
		key := configKey + ".retries"
		var n int64
		switch x := v.(type) {
		case int:
			n = int64(x)
		case int64:
			n = x
		case uint64:
			if x > math.MaxInt32 {
				return 0, 0, fmt.Errorf("llm: config key %q is too large: %d", key, x)
			}
			n = int64(x)
		default:
			return 0, 0, fmt.Errorf("llm: config key %q must be an integer, got %T", key, v)
		}
		if n < 0 {
			return 0, 0, fmt.Errorf("llm: config key %q must be >= 0, got %d", key, n)
		}
		if n > math.MaxInt32 {
			return 0, 0, fmt.Errorf("llm: config key %q is too large: %d", key, n)
		}
		retries = int(n)
	}
	if v, present := section["first_byte_timeout"]; present && v != nil {
		key := configKey + ".first_byte_timeout"
		s, ok := v.(string)
		if !ok {
			return 0, 0, fmt.Errorf("llm: config key %q must be a duration string such as \"30s\", got %T", key, v)
		}
		d, perr := time.ParseDuration(s)
		if perr != nil {
			return 0, 0, fmt.Errorf("llm: config key %q must be a duration string such as \"30s\": %w", key, perr)
		}
		if d <= 0 {
			return 0, 0, fmt.Errorf("llm: config key %q must be > 0, got %q", key, s)
		}
		firstByte = d
	}
	return retries, firstByte, nil
}

func stringField(section map[string]any, key string) (string, error) {
	v, present := section[key]
	if !present || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("llm: config key %q must be a string, got %T", configKey+"."+key, v)
	}
	return s, nil
}

// message is one OpenAI chat-format message.
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest is the OpenAI-compatible /chat/completions request body
// V12 fixes: model plus a messages array carrying the system/user prompt
// pair every flow uses.
type chatRequest struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Stream   bool      `json:"stream,omitempty"`
}

// chatResponse is the slice of the OpenAI-compatible response this
// client reads: the first choice's assistant message content. Every
// other field a real endpoint sends (usage, finish_reason, id, ...) is
// ignored — the surface this client needs is exactly this much.
type chatResponse struct {
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
}

// Complete sends one system/user prompt pair — the posture every
// wake/brief/retro flow uses — to the configured endpoint and returns the
// first choice's assistant message content verbatim.
//
// A non-2xx response or a malformed response body is a plain error
// naming the endpoint and, for non-2xx, the status and response body —
// enough for a verb to report a clear failure without this package
// guessing at a clasterr code a later verb Matter hasn't chosen yet.
//
// By default the request carries "stream": true and a text/event-stream
// reply is read as SSE (see readStream); an endpoint that answers with
// plain JSON anyway, or llm.stream: false, takes the JSON path.
//
// Three limits apply instead of one whole-request timeout: first-byte
// (llm.first_byte_timeout, default FirstByteTimeout: request sent to
// headers), IdleTimeout (silence between body reads) and MaxDuration (the
// whole call, per attempt). A parent context cancel passes the parent's
// error through (wrapped), so errors.Is(err, context.Canceled) holds.
//
// A transient failure is retried up to llm.retries times (default 2, so
// at most three attempts). Transient means a transport error before a
// response (dial, reset, EOF, TLS), the first-byte timeout, the idle
// stall, and HTTP 429 or 5xx. Nothing else is retried: other 4xx, a
// parent cancel or deadline, MaxDuration exceeded, a malformed reply, an
// SSE error event, and a read error after the response began (other than
// the idle stall). The wait
// before attempt n is 1s*2^(n-2), capped at 30s, then jittered to between
// half and all of that. A Retry-After header on a 429 or 5xx sets the wait exactly when it
// is at most 60s; a longer one ends the call with the error. A parent
// cancel during a wait returns at once. An Observer gets PhaseRetry before
// each wait and PhaseStart once per call. When the call made more than one
// attempt, the final error ends with " (after N attempts)".
//
// An Observer runs inside the read loop, so the time it takes counts
// toward IdleTimeout: a slow Observer can make a healthy stream stall.
func (c *Client) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	parent := ctx
	var emit Observer
	if o := observerFrom(ctx); o != nil {
		emit = serialize(o)
		emit(Event{Phase: PhaseStart})
		ctx = httptrace.WithClientTrace(ctx, traceFor(emit))
	}

	endpoint := c.baseURL + chatCompletionsPath

	reqBody, err := json.Marshal(chatRequest{
		Model: c.model,
		Messages: []message{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Stream: c.stream,
	})
	if err != nil {
		return "", fmt.Errorf("llm: encoding request to %s: %w", endpoint, err)
	}

	attempts := c.retries + 1
	for n := 1; ; n++ {
		r := c.attempt(ctx, parent, endpoint, reqBody, emit)
		if r.err == nil {
			return r.content, nil
		}
		if !r.retry || n >= attempts {
			return "", withAttempts(r.err, n)
		}
		d := c.backoff(n+1, r)
		if emit != nil {
			emit(Event{Phase: PhaseRetry, Attempt: n + 1, Attempts: attempts, Delay: d, Err: r.err})
		}
		if err := c.sleep(parent, d); err != nil {
			return "", fmt.Errorf("llm: %s: canceled before retry %d (last error: %v): %w", endpoint, n+1, r.err, err)
		}
	}
}

// withAttempts adds the attempt count to err when there was more than one.
func withAttempts(err error, n int) error {
	if n <= 1 {
		return err
	}
	return fmt.Errorf("%w (after %d attempts)", err, n)
}

// backoff returns the wait before attempt n (n >= 2): the Retry-After
// value when the endpoint sent one, else the jittered exponential delay.
func (c *Client) backoff(n int, r attemptResult) time.Duration {
	if r.hasAfter {
		return r.after
	}
	d := maxBackoff
	if n-2 < 5 {
		d = min(baseBackoff<<(n-2), maxBackoff)
	}
	half := d / 2
	return half + c.jitter(half)
}

// attemptResult is the outcome of one attempt. When err is non-nil, retry
// says whether Complete may try again, and after (when hasAfter) is the
// wait the endpoint asked for.
type attemptResult struct {
	content  string
	err      error
	retry    bool
	after    time.Duration
	hasAfter bool
}

func fail(err error, retry bool) attemptResult { return attemptResult{err: err, retry: retry} }

// attempt makes one request. ctx carries the trace; parent is the
// caller's own context, whose end is never transient.
func (c *Client) attempt(ctx, parent context.Context, endpoint string, reqBody []byte, emit Observer) attemptResult {
	totalCtx, cancelTotal := context.WithTimeout(ctx, c.max)
	defer cancelTotal()
	callCtx, cancel := context.WithCancelCause(totalCtx)
	defer cancel(nil)
	ctx = callCtx

	// classify maps a failure to the idle or total-cap error when that
	// limit ended the call; a parent cancel and every other error pass
	// through (nil return). Only a cancellation-shaped err qualifies, so a
	// malformed-stream error is never relabeled because a timer fired just
	// after it. The bool reports whether the limit is transient (the idle
	// stall is, the total cap is not).
	classify := func(err error) (error, bool) {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, errStalled) {
			return nil, false
		}
		if parent.Err() != nil {
			return nil, false
		}
		if errors.Is(context.Cause(callCtx), errStalled) {
			return fmt.Errorf("llm: %s stalled: no data for %s", endpoint, c.idle), true
		}
		if totalCtx.Err() != nil {
			return fmt.Errorf("llm: %s exceeded %s", endpoint, c.max), false
		}
		return nil, false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return fail(fmt.Errorf("llm: building request to %s: %w", endpoint, err), false)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		if cerr, transient := classify(err); cerr != nil {
			return fail(cerr, transient)
		}
		return fail(fmt.Errorf("llm: calling %s: %w", endpoint, err), transientTransport(parent, err))
	}
	defer func() { _ = resp.Body.Close() }()

	// The idle timer starts once the headers are in, and every Read that
	// returns data resets it. Stopped on every return path.
	idleTimer := time.AfterFunc(c.idle, func() { cancel(errStalled) })
	defer idleTimer.Stop()
	body := &idleReader{rc: resp.Body, timer: idleTimer, idle: c.idle}

	ok2xx := resp.StatusCode >= 200 && resp.StatusCode < 300
	if ok2xx {
		if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil && mt == "text/event-stream" {
			content, err := readStream(body, endpoint, emit)
			if err != nil {
				if cerr, transient := classify(err); cerr != nil {
					return fail(cerr, transient)
				}
				return fail(err, false)
			}
			if emit != nil {
				emit(Event{Phase: PhaseDone})
			}
			return attemptResult{content: content}
		}
	}

	respBody, err := io.ReadAll(body)
	if err != nil {
		if cerr, transient := classify(err); cerr != nil {
			return fail(cerr, transient)
		}
		return fail(fmt.Errorf("llm: reading response from %s: %w", endpoint, err), false)
	}

	if !ok2xx {
		r := fail(fmt.Errorf("llm: %s returned %s: %s", endpoint, resp.Status, strings.TrimSpace(string(respBody))), false)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			r.retry = true
			if d, ok := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
				if d > maxRetryAfter {
					r.retry = false
				} else {
					r.after, r.hasAfter = d, true
				}
			}
		}
		return r
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return fail(fmt.Errorf("llm: %s returned malformed JSON: %w", endpoint, err), false)
	}
	if len(parsed.Choices) == 0 {
		return fail(fmt.Errorf("llm: %s returned no choices", endpoint), false)
	}

	if emit != nil {
		emit(Event{Phase: PhaseDone})
	}
	return attemptResult{content: parsed.Choices[0].Message.Content}
}

// transientTransport reports whether a failure of http.Client.Do is worth
// another attempt: any transport error (dial, reset, EOF, the first-byte
// timeout) except a parent cancel and a certificate verification failure,
// which a retry cannot fix. The first-byte timeout is a net.Error with
// Timeout() true, for HTTP/1 and for HTTP/2 alike.
func transientTransport(parent context.Context, err error) bool {
	if parent.Err() != nil {
		return false
	}
	var cve *tls.CertificateVerificationError
	return !errors.As(err, &cve)
}

// parseRetryAfter reads a Retry-After value: whole seconds or an HTTP
// date. A date in the past is a zero wait. ok is false for an absent or
// unreadable value.
func parseRetryAfter(v string, now time.Time) (d time.Duration, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if strings.Trim(v, "0123456789") == "" {
		// Delay-seconds. A value too large to parse is still a wait
		// longer than maxRetryAfter, never a missing header.
		secs, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return maxRetryAfter + time.Second, true
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}
	return 0, false
}

// sleepCtx waits d or until ctx ends, returning ctx's error in that case.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
