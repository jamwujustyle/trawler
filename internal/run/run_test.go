package run

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/profile"
	"github.com/jamwujustyle/trawler/internal/store"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

type fakeSource struct {
	id       string
	interval time.Duration
	jobs     []job.Job
	err      error
	calls    int
}

func (f *fakeSource) ID() string                 { return f.id }
func (f *fakeSource) MinInterval() time.Duration { return f.interval }
func (f *fakeSource) Fetch(context.Context) ([]job.Job, error) {
	f.calls++
	return f.jobs, f.err
}

type fakeNotifier struct {
	sent      []store.Record
	notices   []string
	feedback  []Feedback
	next      int64
	confirmed []Feedback
}

func (f *fakeNotifier) Feedback(_ context.Context, offset int64) ([]Feedback, int64, error) {
	fb := f.feedback
	f.feedback = nil
	if fb == nil {
		return nil, offset, nil
	}
	return fb, f.next, nil
}
func (f *fakeNotifier) Confirm(_ context.Context, fb Feedback) error {
	f.confirmed = append(f.confirmed, fb)
	return nil
}
func (f *fakeNotifier) Send(_ context.Context, r store.Record) (int64, error) {
	f.sent = append(f.sent, r)
	return int64(1000 + len(f.sent)), nil
}
func (f *fakeNotifier) Notice(_ context.Context, text string) error {
	f.notices = append(f.notices, text)
	return nil
}

func testProfile(t *testing.T, edit func(string) string) *profile.Profile {
	t.Helper()
	data, err := os.ReadFile("../../profile.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "max_messages_per_run: 8", "max_messages_per_run: 2", 1)
	if edit != nil {
		text = edit(text)
	}
	p, err := profile.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func posting(source, id, company, title, desc string) job.Job {
	return job.Job{
		Source: source, Via: "Test", ID: id, Company: company, Title: title,
		Location: "Worldwide", Remote: job.RemoteYes, Employment: job.Contract,
		URL: "https://example.com/" + id, PostedAt: now.Add(-24 * time.Hour), Description: desc,
	}
}

func newRunner(p *profile.Profile, st store.Store, n Notifier, srcs ...*fakeSource) *Runner {
	r := &Runner{Store: st, Notify: n, Profile: p, Now: func() time.Time { return now }, Parallel: 2,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, s := range srcs {
		r.Sources = append(r.Sources, s)
	}
	return r
}

func TestRunSendsMatchesOnceWithinTheCap(t *testing.T) {
	src := &fakeSource{id: "board", jobs: []job.Job{
		posting("board", "1", "Acme", "Full-Stack Engineer", "React, TypeScript, Docker"),
		posting("board", "2", "Beta", "Backend Engineer", "Go, Postgres, Kubernetes"),
		posting("board", "3", "Gamma", "DevOps Engineer", "Terraform, AWS, Docker"),
		posting("board", "4", "Delta", "Account Executive", "Sales"),
	}}
	st, n := store.NewMemory(), &fakeNotifier{}
	r := newRunner(testProfile(t, nil), st, n, src)

	sum, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 4 || sum.Matched != 3 || sum.Rejected != 1 || sum.Sent != 2 {
		t.Fatalf("first run summary %+v", sum)
	}
	if sum.RejectCounts["title:"] != 1 {
		t.Errorf("reject counts %v", sum.RejectCounts)
	}

	sum, err = r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 0 || sum.Sent != 1 || len(n.sent) != 3 {
		t.Fatalf("second run summary %+v, sent %d", sum, len(n.sent))
	}
	keys := map[string]bool{}
	for _, s := range n.sent {
		if keys[s.Key] {
			t.Errorf("sent %s twice", s.Key)
		}
		keys[s.Key] = true
	}
}

func TestRunSkipsCrossPostedDuplicates(t *testing.T) {
	a := &fakeSource{id: "ashby:eleven", jobs: []job.Job{posting("ashby:eleven", "x", "ElevenLabs", "Full-Stack Engineer (Backend Leaning)", "React, Go")}}
	b := &fakeSource{id: "himalayas", jobs: []job.Job{posting("himalayas", "y", "Elevenlabs", "Full Stack Engineer - Backend Leaning", "React, Go")}}
	st, n := store.NewMemory(), &fakeNotifier{}
	sum, err := newRunner(testProfile(t, nil), st, n, a, b).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Sent != 1 || sum.Duplicates != 1 {
		t.Errorf("summary %+v", sum)
	}
}

func TestRunCapsMessagesPerCompany(t *testing.T) {
	src := &fakeSource{id: "board", jobs: []job.Job{
		posting("board", "1", "Busy", "Backend Engineer", "Go, Docker, Kubernetes, AWS"),
		posting("board", "2", "Busy", "Frontend Engineer", "React, TypeScript, Docker, AWS"),
		posting("board", "3", "Busy", "DevOps Engineer", "Terraform, Docker, Kubernetes, AWS"),
		posting("board", "4", "Quiet", "Software Engineer", "Go"),
	}}
	p := testProfile(t, func(s string) string {
		return strings.Replace(s, "max_messages_per_run: 2", "max_messages_per_run: 3", 1)
	})
	n := &fakeNotifier{}
	sum, err := newRunner(p, store.NewMemory(), n, src).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	busy := 0
	for _, s := range n.sent {
		if s.Company == "Busy" {
			busy++
		}
	}
	if sum.Sent != 3 || busy != 2 {
		t.Errorf("sent %d with %d from one company; want 3 with 2", sum.Sent, busy)
	}
}

func TestRunReevaluatesRejectsAfterProfileChange(t *testing.T) {
	src := &fakeSource{id: "board", jobs: []job.Job{posting("board", "1", "Acme", "Elixir Engineer", "Elixir and Phoenix")}}
	st := store.NewMemory()
	sum, _ := newRunner(testProfile(t, nil), st, &fakeNotifier{}, src).Run(context.Background())
	if sum.Rejected != 1 {
		t.Fatalf("summary %+v", sum)
	}

	sum, _ = newRunner(testProfile(t, nil), st, &fakeNotifier{}, src).Run(context.Background())
	if sum.New != 0 {
		t.Errorf("same profile re-evaluated %d postings", sum.New)
	}

	withElixir := testProfile(t, func(s string) string {
		return strings.Replace(s, "  - full-stack\n", "  - full-stack\n  - elixir\n  - phoenix\n", 1)
	})
	n := &fakeNotifier{}
	sum, _ = newRunner(withElixir, st, n, src).Run(context.Background())
	if sum.New != 1 || sum.Matched != 1 || len(n.sent) != 1 {
		t.Errorf("after profile change: summary %+v", sum)
	}
}

func TestRunLoadsDetailsAndDefersFailures(t *testing.T) {
	ok := posting("gh", "1", "Acme", "Backend Engineer", "")
	ok.Detail = func(context.Context) (string, error) { return "Go and Kubernetes", nil }
	broken := posting("gh", "2", "Beta", "Backend Engineer", "")
	broken.Detail = func(context.Context) (string, error) { return "", errors.New("timeout") }
	skipped := posting("gh", "3", "Gamma", "Office Manager", "")
	skipped.Detail = func(context.Context) (string, error) {
		t.Error("detail loaded for a posting that failed the screen")
		return "", nil
	}
	src := &fakeSource{id: "gh", jobs: []job.Job{ok, broken, skipped}}
	st := store.NewMemory()
	sum, err := newRunner(testProfile(t, nil), st, &fakeNotifier{}, src).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Matched != 1 || sum.Rejected != 1 || sum.Deferred != 1 {
		t.Errorf("summary %+v", sum)
	}
	known, _ := st.Known(context.Background(), []string{"gh:2"})
	if len(known) != 0 {
		t.Errorf("a posting whose detail failed was stored, so it would never be retried")
	}
}

func TestRunRespectsIntervalsAndReportsFailures(t *testing.T) {
	slow := &fakeSource{id: "remotive", interval: 6 * time.Hour}
	bad := &fakeSource{id: "broken", err: errors.New("status 500")}
	good := &fakeSource{id: "good"}
	st, n := store.NewMemory(), &fakeNotifier{}
	r := newRunner(testProfile(t, nil), st, n, slow, bad, good)
	for i := 0; i < 3; i++ {
		if _, err := r.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if slow.calls != 1 {
		t.Errorf("rate-limited source fetched %d times in a row", slow.calls)
	}
	if len(n.notices) != 1 || !strings.Contains(n.notices[0], "broken") {
		t.Errorf("notices %q", n.notices)
	}

	if _, err := newRunner(testProfile(t, nil), st, n, bad).Run(context.Background()); err == nil {
		t.Error("a run where every source failed reported success")
	}
}

func TestRunRecordsFeedback(t *testing.T) {
	src := &fakeSource{id: "board", jobs: []job.Job{posting("board", "1", "Acme", "Full-Stack Engineer", "React, TypeScript")}}
	st, n := store.NewMemory(), &fakeNotifier{}
	r := newRunner(testProfile(t, nil), st, n, src)
	if _, err := r.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := n.sent[0].ID
	n.feedback, n.next = []Feedback{{JobID: id, Kind: "applied", MessageID: 1001, CallbackID: "cb"}}, 57
	sum, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Feedback != 1 || st.Feedback(id) != "applied" || len(n.confirmed) != 1 {
		t.Errorf("feedback not recorded: summary %+v", sum)
	}
	if off, _ := st.State(context.Background(), "telegram_offset"); off != "57" {
		t.Errorf("offset = %q", off)
	}
}

func TestRunWithPostgresAtFirstRunVolume(t *testing.T) {
	dsn := os.Getenv("TRAWLER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TRAWLER_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var jobs []job.Job
	for i := 0; i < 2500; i++ {
		id := strconv.Itoa(i)
		title, desc := "Account Executive "+id, "Sales"
		if i%100 == 0 {
			title, desc = "Backend Engineer "+id, "Go, Postgres, Docker"
		}
		jobs = append(jobs, posting("bulk", id, "Co"+id, title, desc))
	}
	src := &fakeSource{id: "bulk", jobs: jobs}
	n := &fakeNotifier{}
	r := newRunner(testProfile(t, nil), st, n, src)
	sum, err := r.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 2500 || sum.Matched != 25 || sum.Sent != 2 {
		t.Fatalf("first run %+v", sum)
	}
	sum, err = r.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 0 || sum.Sent != 2 {
		t.Fatalf("second run %+v", sum)
	}
}
