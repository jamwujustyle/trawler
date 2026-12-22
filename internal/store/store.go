package store

import (
	"context"
	"sort"
	"sync"
	"time"
)

const (
	VerdictMatch     = "match"
	VerdictReject    = "reject"
	VerdictDuplicate = "duplicate"
)

// Record is what trawler keeps about a posting. It stores no description
// text, only what a message and later tuning need.
type Record struct {
	ID          int64
	Key         string
	Source      string
	Via         string
	Company     string
	Title       string
	Location    string
	Employment  string
	Pay         string
	URL         string
	PostedAt    time.Time
	ProfileHash string
	Verdict     string
	Reason      string
	Score       int
	Labels      []string
	Warning     string
	Fingerprint string
}

type Known struct {
	Verdict     string
	ProfileHash string
}

type Store interface {
	Known(ctx context.Context, keys []string) (map[string]Known, error)
	Save(ctx context.Context, recs []Record) error
	Pending(ctx context.Context, limit int) ([]Record, error)
	SentBefore(ctx context.Context, fingerprint string, since time.Time) (bool, error)
	MarkSent(ctx context.Context, id, messageID int64, at time.Time) error
	MarkDuplicate(ctx context.Context, id int64) error
	SetFeedback(ctx context.Context, id int64, kind string, at time.Time) error
	State(ctx context.Context, key string) (string, error)
	SetState(ctx context.Context, key, value string) error
	Close()
}

// Memory keeps everything in process. Preview runs and tests use it.
type Memory struct {
	mu     sync.Mutex
	nextID int64
	recs   map[string]*memRecord
	state  map[string]string
}

type memRecord struct {
	Record
	sentAt    time.Time
	messageID int64
	feedback  string
}

func NewMemory() *Memory {
	return &Memory{recs: map[string]*memRecord{}, state: map[string]string{}}
}

func (m *Memory) Known(_ context.Context, keys []string) (map[string]Known, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]Known{}
	for _, k := range keys {
		if r, ok := m.recs[k]; ok {
			out[k] = Known{Verdict: r.Verdict, ProfileHash: r.ProfileHash}
		}
	}
	return out, nil
}

func (m *Memory) Save(_ context.Context, recs []Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range recs {
		if old, ok := m.recs[r.Key]; ok {
			if !old.sentAt.IsZero() {
				continue
			}
			r.ID = old.ID
			old.Record = r
			continue
		}
		m.nextID++
		r.ID = m.nextID
		m.recs[r.Key] = &memRecord{Record: r}
	}
	return nil
}

func (m *Memory) Pending(_ context.Context, limit int) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Record
	for _, r := range m.recs {
		if r.Verdict == VerdictMatch && r.sentAt.IsZero() {
			out = append(out, r.Record)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if !out[i].PostedAt.Equal(out[j].PostedAt) {
			return out[i].PostedAt.After(out[j].PostedAt)
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *Memory) SentBefore(_ context.Context, fp string, since time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.recs {
		if r.Fingerprint == fp && !r.sentAt.IsZero() && r.sentAt.After(since) {
			return true, nil
		}
	}
	return false, nil
}

func (m *Memory) byID(id int64) *memRecord {
	for _, r := range m.recs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (m *Memory) MarkSent(_ context.Context, id, messageID int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.byID(id); r != nil {
		r.sentAt, r.messageID = at, messageID
	}
	return nil
}

func (m *Memory) MarkDuplicate(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.byID(id); r != nil {
		r.Verdict = VerdictDuplicate
	}
	return nil
}

func (m *Memory) SetFeedback(_ context.Context, id int64, kind string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.byID(id); r != nil {
		r.feedback = kind
	}
	return nil
}

func (m *Memory) Feedback(id int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.byID(id); r != nil {
		return r.feedback
	}
	return ""
}

func (m *Memory) State(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state[key], nil
}

func (m *Memory) SetState(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state[key] = value
	return nil
}

func (m *Memory) Close() {}
