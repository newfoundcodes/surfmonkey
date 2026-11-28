package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// Report is what the maintainers read: where readers found the documentation of no use, what they said, and what they looked for.
type Report struct {
	Since     string      `json:"since"`
	Votes     int         `json:"votes"`
	Helpful   int         `json:"helpful"`
	Pages     []PageVotes `json:"pages"`
	Comments  []Comment   `json:"comments"`
	Searches  []Search    `json:"searches"`
	NoResults []Search    `json:"noResults"`
}

// PageVotes is the votes that a page got.
type PageVotes struct {
	Page    string `json:"page"`
	Yes     int    `json:"yes"`
	No      int    `json:"no"`
	Percent int    `json:"percent"`
}

// Comment is what a reader wrote about a page.
type Comment struct {
	Day  string `json:"day"`
	Page string `json:"page"`
	Lang string `json:"lang"`
	Text string `json:"text"`
}

// Search is a search that readers made: how many times, and how many of those times it showed something.
type Search struct {
	Query string `json:"query"`
	Count int    `json:"count"`
	Found int    `json:"found"`
}

// Report reads what was kept since a day (inclusive). Pages are listed when they have minVotes votes or more, the least helpful
// first, and every list has at most limit lines.
func (s *Store) Report(ctx context.Context, since string, minVotes, limit int) (Report, error) {
	r := Report{Since: since, Pages: []PageVotes{}, Comments: []Comment{}, Searches: []Search{}, NoResults: []Search{}}

	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(helpful), 0) FROM feedback WHERE day >= ?`, since).Scan(&r.Votes, &r.Helpful); err != nil {
		return r, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT page, SUM(helpful), COUNT(*) - SUM(helpful), CAST(ROUND(100.0 * SUM(helpful) / COUNT(*)) AS INTEGER)
		FROM feedback WHERE day >= ? GROUP BY page HAVING COUNT(*) >= ?
		ORDER BY 1.0 * SUM(helpful) / COUNT(*), COUNT(*) DESC, page LIMIT ?`, since, minVotes, limit)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var p PageVotes
		if err := rows.Scan(&p.Page, &p.Yes, &p.No, &p.Percent); err != nil {
			_ = rows.Close()
			return r, err
		}
		r.Pages = append(r.Pages, p)
	}
	if err := closeRows(rows); err != nil {
		return r, err
	}

	rows, err = s.db.QueryContext(ctx, `
		SELECT day, page, lang, comment FROM feedback WHERE day >= ? AND comment <> ''
		ORDER BY day DESC, rowid DESC LIMIT ?`, since, limit)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var c Comment
		if err := rows.Scan(&c.Day, &c.Page, &c.Lang, &c.Text); err != nil {
			_ = rows.Close()
			return r, err
		}
		r.Comments = append(r.Comments, c)
	}
	if err := closeRows(rows); err != nil {
		return r, err
	}

	if r.Searches, err = s.searches(ctx, `
		SELECT query, COUNT(*), COALESCE(SUM(results > 0), 0) FROM searches WHERE day >= ?
		GROUP BY query ORDER BY COUNT(*) DESC, query LIMIT ?`, since, limit); err != nil {
		return r, err
	}
	r.NoResults, err = s.searches(ctx, `
		SELECT query, COUNT(*), 0 FROM searches WHERE day >= ? AND results = 0
		GROUP BY query ORDER BY COUNT(*) DESC, query LIMIT ?`, since, limit)
	return r, err
}

func (s *Store) searches(ctx context.Context, query, since string, limit int) ([]Search, error) {
	rows, err := s.db.QueryContext(ctx, query, since, limit)
	if err != nil {
		return nil, err
	}
	out := []Search{}
	for rows.Next() {
		var x Search
		if err := rows.Scan(&x.Query, &x.Count, &x.Found); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, x)
	}
	return out, closeRows(rows)
}

type rowsCloser interface {
	Err() error
	Close() error
}

// closeRows ends a query: the error of the iteration if there was one, else the error of the close.
func closeRows(rows rowsCloser) error {
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	return rows.Close()
}

// WriteJSON writes the report as JSON.
func (r Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteText writes the report as text for a terminal.
func (r Report) WriteText(w io.Writer, minVotes int) error {
	var b strings.Builder
	percent := 0
	if r.Votes > 0 {
		percent = (100*r.Helpful + r.Votes/2) / r.Votes
	}
	fmt.Fprintf(&b, "Feedback and searches since %s\n\n", r.Since)
	fmt.Fprintf(&b, "Votes: %d, of which %d said the page was helpful (%d %%)\n", r.Votes, r.Helpful, percent)

	b.WriteString("\n")
	if len(r.Pages) == 0 {
		fmt.Fprintf(&b, "No page has %d votes or more.\n", minVotes)
	} else {
		fmt.Fprintf(&b, "Pages with %d votes or more, the least helpful first\n", minVotes)
		tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  helpful\t   yes\t    no\tpage")
		for _, p := range r.Pages {
			fmt.Fprintf(tw, "  %5d %%\t%6d\t%6d\t%s\n", p.Percent, p.Yes, p.No, p.Page)
		}
		_ = tw.Flush()
	}

	b.WriteString("\n")
	if len(r.Comments) == 0 {
		b.WriteString("No comments.\n")
	} else {
		b.WriteString("What readers wrote, newest first\n")
		for _, c := range r.Comments {
			fmt.Fprintf(&b, "  %s  %s (%s)\n", c.Day, c.Page, c.Lang)
			for line := range strings.SplitSeq(c.Text, "\n") {
				fmt.Fprintf(&b, "      %s\n", strings.TrimRight(line, "\r"))
			}
		}
	}

	b.WriteString("\n")
	writeSearches(&b, "What readers searched for", "No searches.", r.Searches, true)
	b.WriteString("\n")
	writeSearches(&b, "Searches that showed nothing", "Every search showed something.", r.NoResults, false)

	_, err := io.WriteString(w, b.String())
	return err
}

func writeSearches(b *strings.Builder, title, none string, searches []Search, withFound bool) {
	if len(searches) == 0 {
		b.WriteString(none + "\n")
		return
	}
	b.WriteString(title + "\n")
	tw := tabwriter.NewWriter(b, 0, 4, 2, ' ', 0)
	if withFound {
		fmt.Fprintln(tw, "  times\tfound\tquery")
	} else {
		fmt.Fprintln(tw, "  times\tquery")
	}
	for _, s := range searches {
		if withFound {
			fmt.Fprintf(tw, "  %5d\t%5d\t%s\n", s.Count, s.Found, s.Query)
		} else {
			fmt.Fprintf(tw, "  %5d\t%s\n", s.Count, s.Query)
		}
	}
	_ = tw.Flush()
}
