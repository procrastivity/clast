package retro_test

import (
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retro"
)

// renderRow builds a SessionRow for WriteHuman tests: curated with title
// when title is non-empty, else merely captured; noise names a noise
// reason ("" for real work).
func renderRow(native string, day journal.Day, title, noise string) retro.SessionRow {
	item := journal.WalkItem{
		Key:     journal.SessionKey{Harness: "claude", NativeID: native},
		Session: journal.Session{Harness: "claude", SessionID: native},
	}
	if title != "" {
		item.CurationPresent = true
		item.Curation = journal.Curation{State: journal.StateCurated}
	}
	return retro.SessionRow{Item: item, Day: day, Title: title, SessionFacts: retro.SessionFacts{NoiseReason: noise}}
}

func renderDoc(t *testing.T, d retro.HumanDoc) string {
	t.Helper()
	var b strings.Builder
	if err := retro.WriteHuman(&b, d); err != nil {
		t.Fatalf("WriteHuman: %v", err)
	}
	out := b.String()
	if strings.Contains(out, "\n\n\n") {
		t.Errorf("output has a run of blank lines:\n%s", out)
	}
	if !strings.HasSuffix(out, "\n") || strings.HasSuffix(out, "\n\n") {
		t.Errorf("output does not end with exactly one newline: %q", out)
	}
	for _, h := range []string{"### Sessions", "### Entries", "### Summaries", "####"} {
		if strings.Contains(out, h) {
			t.Errorf("output has the old %q heading:\n%s", h, out)
		}
	}
	return out
}

// TestWriteHuman_MultiDay_ProjectThenDay confirms the project → day →
// session layout over a multi-day window: a "## <project>" heading per
// group in the given order, a bold weekday label per day that has a
// listed session (ascending; a day with only noise gets none), one bullet
// per session ending in its short id comment, the note trimmed and
// indented under its bullet, the project's breadcrumbs after its days,
// global breadcrumbs after every group, and the noise footer last.
func TestWriteHuman_MultiDay_ProjectThenDay(t *testing.T) {
	mon, tue, wed := journal.Day("2026-11-16"), journal.Day("2026-11-17"), journal.Day("2026-11-18")
	crumbAt := time.Date(2026, 11, 17, 15, 4, 0, 0, time.Local)
	slug := "widget"
	doc := retro.HumanDoc{
		Day:         wed,
		WindowStart: mon,
		Groups: []retro.HumanGroup{
			{
				Slug: "widget",
				Sessions: []retro.SessionRow{
					renderRow("dedce2b0-1111-2222", mon, "Fix the thing", ""),
					renderRow("aaaaaaaa-0000", mon, "", ""),
					renderRow("bbbbbbbb-0000", tue, "", retro.NoiseInterrupted),
					renderRow("cccccccc-0000", wed, "Ship it", ""),
				},
				Notes: map[string]string{
					"claude-dedce2b0-1111-2222": "\n\n- **Shipped:** the fix\n\n\n- **Open:** docs\n",
					"claude-cccccccc-0000":      "- **Shipped:** v1",
				},
				Breadcrumbs: []journal.BreadcrumbEntry{{Breadcrumb: journal.Breadcrumb{At: crumbAt, Slug: &slug, Text: "widget crumb"}}},
			},
			{
				Slug:     "-",
				Sessions: []retro.SessionRow{renderRow("dddddddd-0000", tue, "Loose work", "")},
			},
			{
				// Only noise: no heading at all.
				Slug:     "quiet",
				Sessions: []retro.SessionRow{renderRow("eeeeeeee-0000", tue, "", retro.NoiseDismissed)},
			},
		},
		GlobalBreadcrumbs: []journal.BreadcrumbEntry{{Breadcrumb: journal.Breadcrumb{At: crumbAt, Text: "a global note"}}},
	}

	got := renderDoc(t, doc)
	want := `# Retro: 2026-11-16 to 2026-11-18

## widget

**Mon Nov 16**

- Fix the thing <!-- claude-dedce2b0 -->
  - **Shipped:** the fix

  - **Open:** docs
- (captured) <!-- claude-aaaaaaaa -->

**Wed Nov 18**

- Ship it <!-- claude-cccccccc -->
  - **Shipped:** v1

**Breadcrumbs**

- Tue Nov 17 15:04  widget crumb

## (no project)

**Tue Nov 17**

- Loose work <!-- claude-dddddddd -->

## Global breadcrumbs

- Tue Nov 17 15:04  a global note

Not listed: 2 sessions with no real work (1 dismissed, 1 interrupted)
`
	if got != want {
		t.Errorf("WriteHuman =\n%s\nwant\n%s", got, want)
	}
}

// TestWriteHuman_SingleDay_NoDayLabels confirms a single-day window has
// no day level: the session list sits directly under the project
// heading, breadcrumbs show only the time, and the footer is singular
// for one noise session.
func TestWriteHuman_SingleDay_NoDayLabels(t *testing.T) {
	day := journal.Day("2026-11-17")
	slug := "widget"
	doc := retro.HumanDoc{
		Day:         day,
		WindowStart: day,
		Groups: []retro.HumanGroup{{
			Slug: "widget",
			Sessions: []retro.SessionRow{
				renderRow("dedce2b0-1111", day, "Fix the thing", ""),
				renderRow("ffffffff-0000", day, "", retro.NoiseNotSubstantive),
			},
			Notes:       map[string]string{"claude-dedce2b0-1111": "  \n- **Shipped:** the fix\n"},
			Breadcrumbs: []journal.BreadcrumbEntry{{Breadcrumb: journal.Breadcrumb{At: time.Date(2026, 11, 17, 9, 30, 0, 0, time.Local), Slug: &slug, Text: "crumb"}}},
		}},
	}

	got := renderDoc(t, doc)
	want := `# Retro: 2026-11-17

## widget

- Fix the thing <!-- claude-dedce2b0 -->
  - **Shipped:** the fix

**Breadcrumbs**

- 09:30  crumb

Not listed: 1 session with no real work (1 not substantive)
`
	if got != want {
		t.Errorf("WriteHuman =\n%s\nwant\n%s", got, want)
	}
}

// TestWriteHuman_Empty confirms an empty window still reads as a
// document, and that a window holding only noise says so and counts it.
func TestWriteHuman_Empty(t *testing.T) {
	day := journal.Day("2026-11-17")
	got := renderDoc(t, retro.HumanDoc{Day: day, WindowStart: day})
	if want := "# Retro: 2026-11-17\n\nNothing happened in this window.\n"; got != want {
		t.Errorf("WriteHuman (empty) = %q, want %q", got, want)
	}

	onlyNoise := retro.HumanDoc{Day: day, WindowStart: day, Groups: []retro.HumanGroup{{
		Slug: "widget", Sessions: []retro.SessionRow{renderRow("aaaaaaaa", day, "", retro.NoiseInterrupted)},
	}}}
	got = renderDoc(t, onlyNoise)
	want := "# Retro: 2026-11-17\n\nNothing happened in this window.\n\nNot listed: 1 session with no real work (1 interrupted)\n"
	if got != want {
		t.Errorf("WriteHuman (only noise) = %q, want %q", got, want)
	}
}

// TestShortID confirms the short id is the harness plus the first 8
// characters of the native id, and a shorter native id is kept whole.
func TestShortID(t *testing.T) {
	for _, c := range []struct {
		key  journal.SessionKey
		want string
	}{
		{journal.SessionKey{Harness: "claude", NativeID: "dedce2b0-1234-5678"}, "claude-dedce2b0"},
		{journal.SessionKey{Harness: "pi", NativeID: "01a1f587"}, "pi-01a1f587"},
		{journal.SessionKey{Harness: "pi", NativeID: "abc"}, "pi-abc"},
	} {
		if got := retro.ShortID(c.key); got != c.want {
			t.Errorf("ShortID(%+v) = %q, want %q", c.key, got, c.want)
		}
	}
}
