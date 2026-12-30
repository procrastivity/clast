package forge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// The CLI seam follows internal/source/amp's: an injectable runner, one
// time and output budget per call, and the CLI's own login used
// ambiently (ADR-0016).

// stderrCapBytes bounds captured stderr: an error excerpt.
const stderrCapBytes = 64 << 10

// maxDetail bounds the stderr excerpt an error carries.
const maxDetail = 200

var errOverCap = errors.New("forge: output byte cap exceeded")

type budget struct {
	timeout  time.Duration
	maxBytes int64
}

// cliResult is one call's exit code and captured streams.
type cliResult struct {
	stdout []byte
	stderr []byte
	code   int
}

// runFunc runs bin with args under b. ctx already carries b's timeout.
type runFunc func(ctx context.Context, bin string, args []string, b budget) (cliResult, error)

type errKind int

const (
	errMissing errKind = iota // the CLI is not on PATH
	errStart                  // it could not be started
	errTimeout                // the call's time budget expired
	errCap                    // its output passed the byte cap
	errExit                   // it exited non-zero
)

// cliError is one failed CLI call. Its text never holds the arguments:
// they are long, and the caller names the project.
type cliError struct {
	kind   errKind
	bin    string
	detail string
}

func (e *cliError) Error() string { return e.bin + ": " + e.detail }

// cli runs one call and returns its stdout. On a non-zero exit the
// stdout is returned with the error, because gh reports a partial answer
// that way. Only ctx's own end is returned as a context error; a call's
// timeout is a cliError.
func (c *Client) cli(ctx context.Context, bin string, args []string) ([]byte, error) {
	call, cancel := context.WithTimeout(ctx, callBudget.timeout)
	defer cancel()
	res, err := c.run(call, bin, args, callBudget)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(call.Err(), context.DeadlineExceeded) && (err != nil || res.code != 0):
		return nil, &cliError{errTimeout, bin, fmt.Sprintf("timed out after %s", callBudget.timeout)}
	case err != nil:
		return nil, err
	case res.code != 0:
		return res.stdout, &cliError{errExit, bin, excerpt(res.stderr, res.code)}
	}
	return res.stdout, nil
}

// excerpt is stderr's first non-blank line, bounded, for a one-line
// diagnostic.
func excerpt(stderr []byte, code int) string {
	for _, l := range strings.Split(string(stderr), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > maxDetail {
				l = string(r[:maxDetail]) + "…"
			}
			return l
		}
	}
	return fmt.Sprintf("exit code %d", code)
}

// realRun is the production runner. Stdin is the null device, so nothing
// can prompt.
func realRun(ctx context.Context, bin string, args []string, b budget) (cliResult, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return cliResult{}, &cliError{errMissing, bin, "not found on PATH"}
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1",
		"GLAB_NO_PROMPT=1", "GLAB_CHECK_UPDATE=false")
	// A grandchild that keeps the pipes open must not outlive the budget.
	cmd.WaitDelay = time.Second
	stdout, stderr := capWriter{limit: b.maxBytes}, capWriter{limit: stderrCapBytes}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	res := cliResult{stdout: stdout.buf.Bytes(), stderr: stderr.buf.Bytes()}
	var ee *exec.ExitError
	switch {
	case stdout.over:
		return res, &cliError{errCap, bin, fmt.Sprintf("output passed the %d-byte cap", b.maxBytes)}
	case err == nil:
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	default:
		return res, &cliError{errStart, bin, err.Error()}
	}
	return res, nil
}

// capWriter keeps up to limit bytes, then fails the copy that feeds it.
type capWriter struct {
	buf   bytes.Buffer
	limit int64
	over  bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.over || int64(w.buf.Len()+len(p)) > w.limit {
		w.over = true
		return 0, errOverCap
	}
	return w.buf.Write(p)
}
