package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/match"
	"github.com/jamwujustyle/trawler/internal/profile"
	"github.com/jamwujustyle/trawler/internal/source"
	"github.com/jamwujustyle/trawler/internal/store"
)

type Feedback struct {
	JobID      int64
	Kind       string
	MessageID  int64
	CallbackID string
}

type Notifier interface {
	Feedback(ctx context.Context, offset int64) ([]Feedback, int64, error)
	Confirm(ctx context.Context, f Feedback) error
	Send(ctx context.Context, r store.Record) (int64, error)
	Notice(ctx context.Context, text string) error
}

type Runner struct {
	Sources  []source.Source
	Store    store.Store
	Notify   Notifier
	Profile  *profile.Profile
	Log      *slog.Logger
	Now      func() time.Time
	Parallel int
	// DetailLimit caps detail requests per run; the rest wait for the next
	// run.
	DetailLimit int
	// IgnoreIntervals fetches every source regardless of MinInterval.
	IgnoreIntervals bool
	// SendPause spaces out messages to stay under Telegram's rate limit.
	SendPause time.Duration
	// OnEvaluated, when set, sees every evaluated posting with its record.
	OnEvaluated func(j job.Job, r store.Record)
}

type Summary struct {
	Sources      int
	Skipped      int
	Failed       []string
	Fetched      int
	New          int
	Matched      int
	Rejected     int
	Deferred     int
	Sent         int
	Duplicates   int
	Feedback     int
	RejectCounts map[string]int
}

const (
	failureNoticeAfter = 3
	// maxPerCompany keeps one company's many openings from filling a run;
	// the rest wait for later runs.
	maxPerCompany = 2
)

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

func (r *Runner) Run(ctx context.Context) (Summary, error) {
	sum := Summary{RejectCounts: map[string]int{}}
	if err := r.feedback(ctx, &sum); err != nil {
		r.log().Warn("reading feedback failed", "err", err)
	}

	jobs, err := r.collect(ctx, &sum)
	if err != nil {
		return sum, err
	}
	if err := r.evaluate(ctx, jobs, &sum); err != nil {
		return sum, err
	}
	if err := r.send(ctx, &sum); err != nil {
		return sum, err
	}
	return sum, nil
}

func (r *Runner) feedback(ctx context.Context, sum *Summary) error {
	if r.Notify == nil {
		return nil
	}
	raw, err := r.Store.State(ctx, "telegram_offset")
	if err != nil {
		return err
	}
	offset, _ := strconv.ParseInt(raw, 10, 64)
	fbs, next, err := r.Notify.Feedback(ctx, offset)
	if err != nil {
		return err
	}
	for _, f := range fbs {
		if err := r.Store.SetFeedback(ctx, f.JobID, f.Kind, r.now()); err != nil {
			return err
		}
		if err := r.Notify.Confirm(ctx, f); err != nil {
			r.log().Warn("confirming feedback failed", "err", err)
		}
		sum.Feedback++
	}
	if next != offset {
		return r.Store.SetState(ctx, "telegram_offset", strconv.FormatInt(next, 10))
	}
	return nil
}

type fetched struct {
	src  source.Source
	jobs []job.Job
	err  error
}

func (r *Runner) collect(ctx context.Context, sum *Summary) ([]job.Job, error) {
	var due []source.Source
	for _, s := range r.Sources {
		if !r.IgnoreIntervals && s.MinInterval() > 0 {
			last, err := r.Store.State(ctx, "fetched:"+s.ID())
			if err != nil {
				return nil, err
			}
			if t, err := time.Parse(time.RFC3339, last); err == nil && r.now().Sub(t) < s.MinInterval() {
				sum.Skipped++
				continue
			}
		}
		due = append(due, s)
	}
	sum.Sources = len(due)

	results := make([]fetched, len(due))
	sem := make(chan struct{}, max(r.Parallel, 1))
	var wg sync.WaitGroup
	for i, s := range due {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			sctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			jobs, err := s.Fetch(sctx)
			results[i] = fetched{src: s, jobs: jobs, err: err}
		}()
	}
	wg.Wait()

	seen := map[string]bool{}
	var all []job.Job
	for _, res := range results {
		id := res.src.ID()
		if res.err != nil {
			sum.Failed = append(sum.Failed, id)
			r.log().Warn("source failed", "source", id, "err", res.err)
			r.countFailure(ctx, id, res.err)
			continue
		}
		if err := r.Store.SetState(ctx, "fetched:"+id, r.now().UTC().Format(time.RFC3339)); err != nil {
			return nil, err
		}
		if err := r.Store.SetState(ctx, "failures:"+id, "0"); err != nil {
			return nil, err
		}
		for _, j := range res.jobs {
			if j.ID == "" || seen[j.Key()] {
				continue
			}
			seen[j.Key()] = true
			all = append(all, j)
		}
	}
	sum.Fetched = len(all)
	if len(due) > 0 && len(sum.Failed) == len(due) {
		return nil, errors.New("every source failed")
	}
	return all, nil
}

func (r *Runner) countFailure(ctx context.Context, id string, cause error) {
	raw, _ := r.Store.State(ctx, "failures:"+id)
	n, _ := strconv.Atoi(raw)
	n++
	_ = r.Store.SetState(ctx, "failures:"+id, strconv.Itoa(n))
	if n == failureNoticeAfter && r.Notify != nil {
		text := fmt.Sprintf("trawler: source %s has failed %d runs in a row. Last error: %s", id, n, cause)
		if err := r.Notify.Notice(ctx, job.Truncate(text, 600)); err != nil {
			r.log().Warn("failure notice failed", "err", err)
		}
	}
}

func (r *Runner) evaluate(ctx context.Context, jobs []job.Job, sum *Summary) error {
	keys := make([]string, len(jobs))
	for i, j := range jobs {
		keys[i] = j.Key()
	}
	known := map[string]store.Known{}
	for start := 0; start < len(keys); start += 1000 {
		part, err := r.Store.Known(ctx, keys[start:min(start+1000, len(keys))])
		if err != nil {
			return err
		}
		for k, v := range part {
			known[k] = v
		}
	}

	now := r.now()
	var fresh, needDetail []job.Job
	var recs []store.Record
	for _, j := range jobs {
		if k, ok := known[j.Key()]; ok && (k.Verdict != store.VerdictReject || k.ProfileHash == r.Profile.Hash) {
			continue
		}
		sum.New++
		if reason := match.Screen(j, r.Profile, now); reason != "" {
			recs = append(recs, r.record(j, match.Result{Reason: reason}, sum))
			continue
		}
		if j.Description == "" && j.Detail != nil {
			needDetail = append(needDetail, j)
			continue
		}
		fresh = append(fresh, j)
	}

	limit := r.DetailLimit
	if limit <= 0 {
		limit = 300
	}
	if len(needDetail) > limit {
		sum.Deferred = len(needDetail) - limit
		needDetail = needDetail[:limit]
	}
	loaded := make([]job.Job, len(needDetail))
	failed := make([]bool, len(needDetail))
	sem := make(chan struct{}, max(r.Parallel, 1))
	var wg sync.WaitGroup
	for i, j := range needDetail {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			dctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			desc, err := j.Detail(dctx)
			if err != nil {
				failed[i] = true
				return
			}
			j.Description = desc
			loaded[i] = j
		}()
	}
	wg.Wait()
	for i, j := range loaded {
		if failed[i] {
			sum.Deferred++
			continue
		}
		fresh = append(fresh, j)
	}

	for _, j := range fresh {
		recs = append(recs, r.record(j, match.Evaluate(j, r.Profile, now), sum))
	}
	return r.Store.Save(ctx, recs)
}

func (r *Runner) record(j job.Job, res match.Result, sum *Summary) store.Record {
	rec := store.Record{
		Key:         j.Key(),
		Source:      j.Source,
		Via:         j.Via,
		Company:     j.Company,
		Title:       j.Title,
		Location:    j.Location,
		Employment:  string(j.Employment),
		Pay:         j.PayText,
		URL:         j.URL,
		PostedAt:    j.PostedAt,
		ProfileHash: r.Profile.Hash,
		Verdict:     store.VerdictReject,
		Reason:      res.Reason,
		Score:       res.Score,
		Labels:      res.Labels,
		Warning:     res.Warning,
		Fingerprint: j.Fingerprint(),
	}
	if res.Match {
		rec.Verdict = store.VerdictMatch
		sum.Matched++
	} else {
		sum.Rejected++
		sum.RejectCounts[reasonKind(res.Reason)]++
	}
	if r.OnEvaluated != nil {
		r.OnEvaluated(j, rec)
	}
	return rec
}

// reasonKind groups reasons for the summary, which public logs show, so it
// never includes the posting's own text.
func reasonKind(reason string) string {
	for _, prefix := range []string{"title:", "location:", "says:", "score", "pay", "older than"} {
		if len(reason) >= len(prefix) && reason[:len(prefix)] == prefix {
			return prefix
		}
	}
	return reason
}

func (r *Runner) send(ctx context.Context, sum *Summary) error {
	if r.Notify == nil {
		return nil
	}
	// Read past the cap so that skipping a busy company still fills it.
	pending, err := r.Store.Pending(ctx, r.Profile.MaxPerRun*6)
	if err != nil {
		return err
	}
	perCompany := map[string]int{}
	for _, rec := range pending {
		if sum.Sent >= r.Profile.MaxPerRun {
			break
		}
		dup, err := r.Store.SentBefore(ctx, rec.Fingerprint, r.now().Add(-45*24*time.Hour))
		if err != nil {
			return err
		}
		if dup {
			sum.Duplicates++
			if err := r.Store.MarkDuplicate(ctx, rec.ID); err != nil {
				return err
			}
			continue
		}
		company, _, _ := strings.Cut(rec.Fingerprint, "|")
		if perCompany[company] >= maxPerCompany {
			continue
		}
		perCompany[company]++
		if sum.Sent > 0 && r.SendPause > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(r.SendPause):
			}
		}
		msgID, err := r.Notify.Send(ctx, rec)
		if err != nil {
			return fmt.Errorf("sending a match: %w", err)
		}
		if err := r.Store.MarkSent(ctx, rec.ID, msgID, r.now()); err != nil {
			return err
		}
		sum.Sent++
	}
	return nil
}

// Reasons lists reject reasons by how often they occurred.
func (s Summary) Reasons() []string {
	type kv struct {
		k string
		n int
	}
	var kvs []kv
	for k, n := range s.RejectCounts {
		kvs = append(kvs, kv{k, n})
	}
	sort.Slice(kvs, func(i, j int) bool {
		if kvs[i].n != kvs[j].n {
			return kvs[i].n > kvs[j].n
		}
		return kvs[i].k < kvs[j].k
	})
	out := make([]string, len(kvs))
	for i, e := range kvs {
		out[i] = fmt.Sprintf("%s=%d", e.k, e.n)
	}
	return out
}
