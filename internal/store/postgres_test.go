package store

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestPostgres runs against a disposable database named by
// TRAWLER_TEST_DATABASE_URL; it drops and recreates trawler's tables.
func TestPostgres(t *testing.T) {
	dsn := os.Getenv("TRAWLER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TRAWLER_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	p, err := OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.conn.Exec(ctx, `drop table if exists jobs, state`); err != nil {
		t.Fatal(err)
	}
	p.Close()
	p, err = OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	posted := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	recs := []Record{
		{Key: "a:1", Source: "a", Title: "One", Verdict: VerdictMatch, Score: 5, Labels: []string{"stack: go"}, Fingerprint: "acme|one", PostedAt: posted, ProfileHash: "h1"},
		{Key: "a:2", Source: "a", Title: "Two", Verdict: VerdictMatch, Score: 9, Fingerprint: "acme|two", ProfileHash: "h1"},
		{Key: "a:3", Source: "a", Title: "Three", Verdict: VerdictReject, Reason: "not remote", ProfileHash: "h1"},
	}
	if err := p.Save(ctx, recs); err != nil {
		t.Fatal(err)
	}
	known, err := p.Known(ctx, []string{"a:1", "a:3", "missing"})
	if err != nil || len(known) != 2 || known["a:3"].Verdict != VerdictReject || known["a:1"].ProfileHash != "h1" {
		t.Fatalf("Known = %v, %v", known, err)
	}

	pending, err := p.Pending(ctx, 10)
	if err != nil || len(pending) != 2 || pending[0].Title != "Two" || !pending[1].PostedAt.Equal(posted) || pending[1].Labels[0] != "stack: go" {
		t.Fatalf("Pending = %+v, %v", pending, err)
	}

	sentAt := time.Now()
	if err := p.MarkSent(ctx, pending[0].ID, 77, sentAt); err != nil {
		t.Fatal(err)
	}
	if dup, err := p.SentBefore(ctx, "acme|two", sentAt.Add(-time.Hour)); err != nil || !dup {
		t.Errorf("SentBefore = %v, %v", dup, err)
	}
	recs[1].Title = "Changed after sending"
	if err := p.Save(ctx, recs[1:2]); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := p.conn.QueryRow(ctx, `select title from jobs where key = 'a:2'`).Scan(&title); err != nil || title != "Two" {
		t.Errorf("a sent record was overwritten: %q, %v", title, err)
	}

	if err := p.MarkDuplicate(ctx, pending[1].ID); err != nil {
		t.Fatal(err)
	}
	if pending, _ := p.Pending(ctx, 10); len(pending) != 0 {
		t.Errorf("Pending after send and duplicate = %+v", pending)
	}
	if err := p.SetFeedback(ctx, pending[0].ID, "applied", time.Now()); err != nil {
		t.Fatal(err)
	}

	if v, err := p.State(ctx, "telegram_offset"); err != nil || v != "" {
		t.Errorf("missing state = %q, %v", v, err)
	}
	for _, v := range []string{"5", "6"} {
		if err := p.SetState(ctx, "telegram_offset", v); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := p.State(ctx, "telegram_offset"); v != "6" {
		t.Errorf("state = %q", v)
	}
}
