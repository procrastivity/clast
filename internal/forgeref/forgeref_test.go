package forgeref

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/procrastivity/clast/internal/journal"
)

// Every host here is made up; the example.* hosts are the reserved ones
// the filter drops.

func mr(n, url string) journal.Ref { return journal.Ref{Ref: "!" + n, Kind: journal.RefMR, URL: url} }

func issue(n, url string) journal.Ref {
	return journal.Ref{Ref: "#" + n, Kind: journal.RefIssue, URL: url}
}

func workItem(n, url string) journal.Ref {
	return journal.Ref{Ref: "#" + n, Kind: journal.RefWorkItem, URL: url}
}

func pr(n, url string) journal.Ref { return journal.Ref{Ref: "#" + n, Kind: journal.RefPR, URL: url} }

func TestScan(t *testing.T) {
	const glMR = "https://gitlab.corp.internal/team/app/-/merge_requests/42"
	cases := []struct {
		name string
		in   string
		want []journal.Ref
	}{
		{"none", "no links here, just https://git.acme.dev/team/app", nil},
		{"gitlab mr", "see " + glMR + " please", []journal.Ref{mr("42", glMR)}},
		{
			"gitlab issue and work item",
			"https://git.acme.dev/a/b/-/issues/7 and https://git.acme.dev/a/b/-/work_items/8",
			[]journal.Ref{
				issue("7", "https://git.acme.dev/a/b/-/issues/7"),
				workItem("8", "https://git.acme.dev/a/b/-/work_items/8"),
			},
		},
		{
			"nested groups",
			"https://git.acme.dev/org/platform/sub.team/svc-api/-/merge_requests/1234",
			[]journal.Ref{mr("1234", "https://git.acme.dev/org/platform/sub.team/svc-api/-/merge_requests/1234")},
		},
		{
			"port and host case",
			"https://Git.Acme.Dev:8443/a/b/-/merge_requests/3",
			[]journal.Ref{mr("3", "https://git.acme.dev:8443/a/b/-/merge_requests/3")},
		},
		{
			"github pr and issue",
			"https://github.com/acme/widget/pull/17 then https://github.com/acme/widget/issues/18",
			[]journal.Ref{
				pr("17", "https://github.com/acme/widget/pull/17"),
				issue("18", "https://github.com/acme/widget/issues/18"),
			},
		},
		{
			"github host spelled differently",
			"https://www.GitHub.com/acme/widget/pull/5",
			[]journal.Ref{pr("5", "https://github.com/acme/widget/pull/5")},
		},
		{
			"suffix stripping",
			strings.Join([]string{
				glMR + "/diffs",
				glMR + "#note_123",
				glMR + "/diffs?view=parallel#abc",
				"(" + glMR + ").",
				glMR + ",",
				"https://github.com/acme/widget/pull/17/files?w=1",
				"https://github.com/acme/widget/issues/18#issuecomment-99",
			}, "\n"),
			[]journal.Ref{
				mr("42", glMR),
				pr("17", "https://github.com/acme/widget/pull/17"),
				issue("18", "https://github.com/acme/widget/issues/18"),
			},
		},
		{
			"duplicates keep first-seen order",
			"https://git.acme.dev/a/b/-/issues/2 " + glMR + " https://git.acme.dev/a/b/-/issues/2 " + glMR + "/diffs",
			[]journal.Ref{issue("2", "https://git.acme.dev/a/b/-/issues/2"), mr("42", glMR)},
		},
		{
			"json escapes after the number",
			`{"text":"opened ` + glMR + `\nnext","b":"<a href=\"https://git.acme.dev/a/b/-/issues/9\">x</a>","c":"https://git.acme.dev/a/b/-/issues/10>","d":"https://git.acme.dev/a/b/-/issues/11\t"}`,
			[]journal.Ref{
				mr("42", glMR),
				issue("9", "https://git.acme.dev/a/b/-/issues/9"),
				issue("10", "https://git.acme.dev/a/b/-/issues/10"),
				issue("11", "https://git.acme.dev/a/b/-/issues/11"),
			},
		},
		{
			"json escape before the link",
			`"line one\nhttps://git.acme.dev/a/b/-/issues/12"`,
			[]journal.Ref{issue("12", "https://git.acme.dev/a/b/-/issues/12")},
		},
		{
			"escaped slashes",
			`"https:\/\/git.acme.dev\/a\/b\/-\/merge_requests\/5\/diffs"`,
			[]journal.Ref{mr("5", "https://git.acme.dev/a/b/-/merge_requests/5")},
		},
		{
			"github paths on other hosts are not prs",
			"https://coverage.acme.dev/gh/acme/widget/pull/17 https://git.acme.dev/acme/widget/pull/3 https://github.com.acme.dev/a/b/pull/1",
			nil,
		},
		{
			"dotless and reserved hosts dropped",
			strings.Join([]string{
				"https://localhost/a/b/-/merge_requests/1",
				"https://gitlab/a/b/-/merge_requests/2",
				"https://example.com/a/b/-/merge_requests/3",
				"https://gitlab.example.org/a/b/-/issues/4",
				"https://example.net/a/b/-/work_items/5",
			}, " "),
			nil,
		},
		{
			"near misses",
			strings.Join([]string{
				"https://git.acme.dev/a/b/-/merge_requests/new",
				"https://git.acme.dev/a/b/-/merge_requests/12abc",
				"https://git.acme.dev/a/-/issues/3", // a project needs a namespace
				"http://git.acme.dev/a/b/-/issues/4",
				"https://github.com/acme/pull/5",
				"https://github.com/acme/widget/pulls/6",
			}, " "),
			nil,
		},
		{
			"number glued to the next link",
			glMR + "https://git.acme.dev/a/b/-/issues/2",
			[]journal.Ref{issue("2", "https://git.acme.dev/a/b/-/issues/2")},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Scan(strings.NewReader(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Scan =\n %v\nwant\n %v", got, c.want)
			}
		})
	}
}

// A link straddling a read boundary is matched whole, never cut short
// at the boundary: the number continues in the next read.
func TestScanAcrossChunkBoundary(t *testing.T) {
	link := "https://git.acme.dev/a/b/-/merge_requests/123456"
	for _, cut := range []int{len(link) - 1, len(link) - 3, len("https://git.acme.dev/a/b/-/"), 5} {
		pad := strings.Repeat("x", overlap+chunkSize-cut)
		in := pad + link + " tail https://github.com/acme/widget/pull/9"
		got, err := Scan(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		want := []journal.Ref{
			mr("123456", link),
			pr("9", "https://github.com/acme/widget/pull/9"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("cut %d: Scan = %v, want %v", cut, got, want)
		}
	}
}

// Many chunks, read a byte at a time: order and dedupe hold across
// steps.
func TestScanLargeInput(t *testing.T) {
	var b bytes.Buffer
	for i := range 3000 {
		fmt.Fprintf(&b, `{"text":"step %d https://git.acme.dev/a/b/-/issues/%d\n"}`+"\n", i, i%500)
		b.WriteString(strings.Repeat("y", 900))
	}
	got, err := Scan(iotest.OneByteReader(&b))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 500 {
		t.Fatalf("got %d refs, want 500", len(got))
	}
	for i, r := range got {
		if want := fmt.Sprintf("#%d", i); r.Ref != want {
			t.Fatalf("ref %d = %q, want %q", i, r.Ref, want)
		}
	}
}

func TestScanReadError(t *testing.T) {
	boom := errors.New("boom")
	if _, err := Scan(io.MultiReader(strings.NewReader("https://git.acme.dev/a/b/-/issues/1 "), iotest.ErrReader(boom))); !errors.Is(err, boom) {
		t.Errorf("Scan err = %v, want boom", err)
	}
}

func TestMerge(t *testing.T) {
	a := []journal.Ref{issue("1", "https://git.acme.dev/a/b/-/issues/1"), mr("2", "https://git.acme.dev/a/b/-/merge_requests/2")}
	b := []journal.Ref{mr("2", "https://git.acme.dev/a/b/-/merge_requests/2"), pr("3", "https://github.com/acme/widget/pull/3")}
	got := Merge(a, nil, b)
	want := []journal.Ref{a[0], a[1], b[1]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge = %v, want %v", got, want)
	}
	if Merge() != nil {
		t.Error("Merge() of nothing is not nil")
	}
}
