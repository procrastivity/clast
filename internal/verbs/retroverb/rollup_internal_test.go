package retroverb

import "testing"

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
}
