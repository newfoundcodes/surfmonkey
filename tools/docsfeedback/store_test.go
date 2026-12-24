package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func seeded(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "feedback.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	vote := func(d, page string, helpful bool, comment string) {
		t.Helper()
		if err := store.AddFeedback(ctx, d, page, "en", helpful, comment); err != nil {
			t.Fatal(err)
		}
	}
	search := func(d, q string, results int) {
		t.Helper()
		if err := store.AddSearch(ctx, d, q, "en", results); err != nil {
			t.Fatal(err)
		}
	}
	// /guides/pdf/: 1 of 4 helpful; /guides/screenshots/: 3 of 3; /api/overview/: 1 of 2 (too few for the list); older than the window: 5 votes.
	for i := range 4 {
		vote("2026-11-20", "/guides/pdf/", i == 0, "")
	}
	vote("2026-11-26", "/guides/pdf/", false, "The margins example is wrong.")
	vote("2026-11-27", "/guides/pdf/", false, "two\nlines")
	for range 3 {
		vote("2026-11-21", "/guides/screenshots/", true, "")
	}
	vote("2026-11-21", "/api/overview/", true, "")
	vote("2026-11-22", "/api/overview/", false, "")
	for range 5 {
		vote("2026-09-01", "/old/", false, "from the past")
	}
	search("2026-11-20", "pdf margins", 0)
	search("2026-11-21", "pdf margins", 0)
	search("2026-11-22", "pdf margins", 4)
	search("2026-11-23", "waituntil", 7)
	search("2026-11-23", "waituntil", 7)
	search("2026-11-24", "zzz", 0)
	search("2026-09-01", "old search", 0)
	return store
}

func TestTheReportSaysWhereReadersFoundNoHelp(t *testing.T) {
	store := seeded(t)
	r, err := store.Report(context.Background(), "2026-11-01", 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	if r.Since != "2026-11-01" || r.Votes != 11 || r.Helpful != 5 {
		t.Errorf("since %s, %d votes, %d helpful; want 11 votes of which 5 (1 + 3 + 1)", r.Since, r.Votes, r.Helpful)
	}
	// The least helpful page first, and only pages with three votes or more: /api/overview/ has two.
	want := []PageVotes{{Page: "/guides/pdf/", Yes: 1, No: 5, Percent: 17}, {Page: "/guides/screenshots/", Yes: 3, No: 0, Percent: 100}}
	if len(r.Pages) != len(want) || r.Pages[0] != want[0] || r.Pages[1] != want[1] {
		t.Errorf("pages = %+v, want %+v", r.Pages, want)
	}
	if len(r.Comments) != 2 || r.Comments[0].Text != "two\nlines" || r.Comments[0].Day != "2026-11-27" || r.Comments[1].Text != "The margins example is wrong." {
		t.Errorf("comments = %+v, want the newest first", r.Comments)
	}
	if len(r.Searches) != 3 || r.Searches[0] != (Search{Query: "pdf margins", Count: 3, Found: 1}) || r.Searches[1] != (Search{Query: "waituntil", Count: 2, Found: 2}) {
		t.Errorf("searches = %+v", r.Searches)
	}
	if len(r.NoResults) != 2 || r.NoResults[0] != (Search{Query: "pdf margins", Count: 2}) || r.NoResults[1] != (Search{Query: "zzz", Count: 1}) {
		t.Errorf("no results = %+v", r.NoResults)
	}
}

func TestTheReportReadsOnlyTheWindowAndOnlyTheLimit(t *testing.T) {
	store := seeded(t)
	r, err := store.Report(context.Background(), "2026-09-01", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Votes != 16 {
		t.Errorf("votes = %d, want 16 with the old ones in", r.Votes)
	}
	if len(r.Pages) != 1 || r.Pages[0].Page != "/old/" || len(r.Comments) != 1 || len(r.Searches) != 1 || len(r.NoResults) != 1 {
		t.Errorf("lists are not one line each: %+v", r)
	}
	empty, err := store.Report(context.Background(), "2027-01-01", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Votes != 0 || empty.Pages == nil || empty.Comments == nil || empty.Searches == nil || empty.NoResults == nil {
		t.Errorf("an empty report has nil lists, which JSON writes as null: %+v", empty)
	}
}

func TestTheReportInTextAndInJSON(t *testing.T) {
	store := seeded(t)
	r, err := store.Report(context.Background(), "2026-11-01", 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	if err := r.WriteText(&text, 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Feedback and searches since 2026-11-01",
		"Votes: 11, of which 5 said the page was helpful (45 %)",
		"Pages with 3 votes or more, the least helpful first",
		"/guides/pdf/",
		"2026-11-27  /guides/pdf/ (en)",
		"      two\n      lines\n",
		"What readers searched for",
		"Searches that showed nothing",
		"zzz",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("the text has no %q:\n%s", want, text.String())
		}
	}
	if strings.Index(text.String(), "/guides/pdf/") > strings.Index(text.String(), "/guides/screenshots/") {
		t.Error("the page that helped least is not first")
	}

	var out bytes.Buffer
	if err := r.WriteJSON(&out); err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || back.Votes != 11 || len(back.Pages) != 2 {
		t.Errorf("json: %v %+v", err, back)
	}

	empty, _ := seeded(t).Report(context.Background(), "2027-01-01", 3, 10)
	text.Reset()
	if err := empty.WriteText(&text, 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Votes: 0, of which 0 said the page was helpful (0 %)", "No page has 3 votes or more.", "No comments.", "No searches.", "Every search showed something."} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("an empty report has no %q:\n%s", want, text.String())
		}
	}
}

func TestPurgeDeletesWhatIsOlderThanTheDay(t *testing.T) {
	store := seeded(t)
	ctx := context.Background()
	n, err := store.Purge(ctx, "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	if n != 6 { // five old votes and one old search
		t.Errorf("deleted %d rows, want 6", n)
	}
	f, s, err := store.Count(ctx)
	if err != nil || f != 11 || s != 6 {
		t.Errorf("%d votes and %d searches are left, want 11 and 6 (%v)", f, s, err)
	}
	// The day itself stays: a row of the cut-off day is not older than it.
	if n, _ := store.Purge(ctx, "2026-11-20"); n != 0 {
		t.Errorf("deleted %d rows of the day that was the limit", n)
	}
}

func TestWhatIsKeptSurvivesAReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "feedback.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddFeedback(context.Background(), "2026-11-27", "/", "en", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if f, _, err := again.Count(context.Background()); err != nil || f != 1 {
		t.Errorf("%d votes after a reopen, want 1 (%v)", f, err)
	}
}

func TestADatabaseThatCannotBeOpenedSaysSo(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenStore(dir); err == nil { // a directory is not a database
		t.Error("a directory was opened as a database")
	}
	if store, err := OpenStore(filepath.Join(dir, "a-file", "inside", "x.db")); err != nil {
		t.Errorf("a folder that does not exist yet was not made: %v", err)
	} else if err := store.Close(); err != nil {
		t.Error(err)
	}
}

func TestAStoreThatIsClosedFailsEveryCallAndSaysSo(t *testing.T) {
	store := seeded(t)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.AddFeedback(ctx, "2026-11-27", "/", "en", true, ""); err == nil {
		t.Error("AddFeedback on a closed store did not fail")
	}
	if err := store.AddSearch(ctx, "2026-11-27", "pdf", "en", 1); err == nil {
		t.Error("AddSearch on a closed store did not fail")
	}
	if _, err := store.Purge(ctx, "2026-11-27"); err == nil {
		t.Error("Purge on a closed store did not fail")
	}
	if _, _, err := store.Count(ctx); err == nil {
		t.Error("Count on a closed store did not fail")
	}
	if _, err := store.Report(ctx, "2026-11-01", 1, 10); err == nil {
		t.Error("Report on a closed store did not fail")
	}
	if err := store.Ping(ctx); err == nil {
		t.Error("Ping on a closed store did not fail")
	}
}

// A database that is not the one of this tool fails the report at the query that it cannot answer, whichever it is.
func TestAReportOfADatabaseWithoutItsTablesFailsAtEachQuery(t *testing.T) {
	for _, drop := range [][]string{{"feedback"}, {"searches"}} {
		store := seeded(t)
		for _, table := range drop {
			if _, err := store.db.Exec(`DROP TABLE ` + table); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Report(context.Background(), "2026-11-01", 1, 10); err == nil {
			t.Errorf("a report without %v did not fail", drop)
		}
	}
	// Each query on its own: a table that has lost the column that one of them reads.
	for _, column := range []string{"page", "comment", "query", "results"} {
		store := seeded(t)
		table := "feedback"
		if column == "query" || column == "results" {
			table = "searches"
		}
		if _, err := store.db.Exec(`ALTER TABLE ` + table + ` DROP COLUMN ` + column); err != nil {
			// A column that an index uses cannot be dropped; the index goes first.
			_, _ = store.db.Exec(`DROP INDEX IF EXISTS ` + table + `_` + column)
			if _, err := store.db.Exec(`ALTER TABLE ` + table + ` DROP COLUMN ` + column); err != nil {
				t.Fatalf("drop %s: %v", column, err)
			}
		}
		if _, err := store.Report(context.Background(), "2026-11-01", 1, 10); err == nil {
			t.Errorf("a report of a table without %s did not fail", column)
		}
	}
}
