package retroverb_test

import (
	"context"
	"os/exec"
	"reflect"
	"testing"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// TestConfirmRefs covers which refs are looked up, in which project, and
// that only the page's copy of the document gains the confirmed ones.
func TestConfirmRefs(t *testing.T) {
	root, clone := t.TempDir(), t.TempDir()
	if err := journal.WriteProject(root, "widget", journal.Project{ID: "p1", Slug: "widget", Remote: "gitlab.example.com:2222/group/widget"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:me/dotfiles.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = clone
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	remotes, err := retroverb.LoadRemotes(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := remotes.Hosts(); !reflect.DeepEqual(got, forge.Hosts{"github.com": true, "gitlab.example.com": true}) {
		t.Errorf("Hosts = %v", got)
	}

	day := journal.Day("2026-09-11")
	doc := retroverb.Fold(oneEntryResult(day, "body"), map[string]string{
		"claude-sess-01": "Fixed #12 and !5, saw #99, and `#7`.",
	})
	proven := journal.Ref{Ref: "!5", Kind: journal.RefMR, URL: widgetMR5}
	doc.Groups[0].Sessions[0].Item.Session.Refs = []journal.Ref{proven}

	// A second group: an unregistered clone, known by its origin only.
	other := retroverb.Fold(oneEntryResult(day, "body"), map[string]string{"claude-sess-01": "Closed #12."}).Groups[0]
	other.Slug = "dotfiles (unregistered)"
	other.Sessions[0].Item.Key.NativeID = "sess-02"
	other.Sessions[0].Item.Session.Cwd = clone
	other.Entries[0].Item.Key.NativeID = "sess-02"
	doc.Groups = append(doc.Groups, other)

	issue12 := forge.Key{Host: "gitlab.example.com", Path: "group/widget", Ref: "#12"}
	dot12 := forge.Key{Host: "github.com", Path: "me/dotfiles", Ref: "#12"}
	var asked []forge.Key
	ctx := context.Background()
	page, _, _, _, err := retroverb.ConfirmRefs(ctx, doc, remotes.Facts(ctx, doc), false,
		func(_ context.Context, keys []forge.Key) (forge.Result, forge.FactStats, error) {
			asked = keys
			return forge.Result{Items: map[forge.Key]forge.Item{
				issue12: {Kind: journal.RefIssue, URL: widgetIssue12, Title: "x"},
				dot12:   {Kind: journal.RefIssue, URL: dotfiles12, Title: "y"},
			}}, forge.FactStats{}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if want := []forge.Key{issue12, {Host: "gitlab.example.com", Path: "group/widget", Ref: "#99"}, dot12}; !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %+v\nwant %+v", asked, want)
	}
	confirmed := journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12}
	if got := page.Groups[0].Sessions[0].Item.Session.Refs; !reflect.DeepEqual(got, []journal.Ref{proven, confirmed}) {
		t.Errorf("page refs = %+v", got)
	}
	if got := page.Groups[1].Sessions[0].Item.Session.Refs; len(got) != 1 || got[0].URL != dotfiles12 {
		t.Errorf("unregistered group refs = %+v", got)
	}
	if got := doc.Groups[0].Sessions[0].Item.Session.Refs; len(got) != 1 {
		t.Errorf("the source document changed: %+v", got)
	}
}
