package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

// Postgres keeps state in a Postgres database such as a free Neon project.
type Postgres struct {
	conn *pgx.Conn
}

const schema = `
create table if not exists jobs (
	id           bigserial primary key,
	key          text not null unique,
	source       text not null,
	via          text not null default '',
	company      text not null default '',
	title        text not null default '',
	location     text not null default '',
	employment   text not null default '',
	pay          text not null default '',
	url          text not null default '',
	posted_at    timestamptz,
	first_seen   timestamptz not null default now(),
	evaluated_at timestamptz not null default now(),
	profile_hash text not null default '',
	verdict      text not null,
	reason       text not null default '',
	score        integer not null default 0,
	labels       text[] not null default '{}',
	warning      text not null default '',
	fingerprint  text not null default '',
	sent_at      timestamptz,
	message_id   bigint,
	feedback     text not null default '',
	feedback_at  timestamptz
);
create index if not exists jobs_pending on jobs (score desc, posted_at desc) where verdict = 'match' and sent_at is null;
create index if not exists jobs_sent_fingerprint on jobs (fingerprint, sent_at) where sent_at is not null;
create table if not exists state (
	k          text primary key,
	v          text not null,
	updated_at timestamptz not null default now()
);
`

// OpenPostgres connects and creates the tables if needed. Connection errors
// name the database host and user, which a public CI log must not show, so
// their details are printed only when TRAWLER_VERBOSE is set.
func OpenPostgres(ctx context.Context, dsn string) (*Postgres, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, hide("parse DATABASE_URL", err)
	}
	cfg.ConnectTimeout = 30 * time.Second
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, hide("connect to the database", err)
	}
	if _, err := conn.Exec(ctx, schema); err != nil {
		conn.Close(ctx)
		return nil, fmt.Errorf("create tables: %w", err)
	}
	return &Postgres{conn: conn}, nil
}

func hide(what string, err error) error {
	if os.Getenv("TRAWLER_VERBOSE") != "" {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s failed (details hidden; run with TRAWLER_VERBOSE=1 locally to see them)", what)
}

func (p *Postgres) Close() { p.conn.Close(context.Background()) }

func (p *Postgres) Known(ctx context.Context, keys []string) (map[string]Known, error) {
	rows, err := p.conn.Query(ctx, `select key, verdict, profile_hash from jobs where key = any($1)`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Known{}
	for rows.Next() {
		var k string
		var kn Known
		if err := rows.Scan(&k, &kn.Verdict, &kn.ProfileHash); err != nil {
			return nil, err
		}
		out[k] = kn
	}
	return out, rows.Err()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (p *Postgres) Save(ctx context.Context, recs []Record) error {
	if len(recs) == 0 {
		return nil
	}
	const q = `
insert into jobs (key, source, via, company, title, location, employment, pay, url, posted_at,
	profile_hash, verdict, reason, score, labels, warning, fingerprint)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
on conflict (key) do update set
	source = excluded.source, via = excluded.via, company = excluded.company, title = excluded.title,
	location = excluded.location, employment = excluded.employment, pay = excluded.pay, url = excluded.url,
	posted_at = excluded.posted_at, profile_hash = excluded.profile_hash, verdict = excluded.verdict,
	reason = excluded.reason, score = excluded.score, labels = excluded.labels, warning = excluded.warning,
	fingerprint = excluded.fingerprint, evaluated_at = now()
where jobs.sent_at is null`
	b := &pgx.Batch{}
	for _, r := range recs {
		labels := r.Labels
		if labels == nil {
			labels = []string{}
		}
		b.Queue(q, r.Key, r.Source, r.Via, r.Company, r.Title, r.Location, r.Employment, r.Pay, r.URL,
			nullTime(r.PostedAt), r.ProfileHash, r.Verdict, r.Reason, r.Score, labels, r.Warning, r.Fingerprint)
	}
	return p.conn.SendBatch(ctx, b).Close()
}

func (p *Postgres) Pending(ctx context.Context, limit int) ([]Record, error) {
	rows, err := p.conn.Query(ctx, `
select id, key, source, via, company, title, location, employment, pay, url, posted_at,
	profile_hash, verdict, reason, score, labels, warning, fingerprint
from jobs where verdict = 'match' and sent_at is null
order by score desc, posted_at desc nulls last, id
limit $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var r Record
		var posted *time.Time
		if err := rows.Scan(&r.ID, &r.Key, &r.Source, &r.Via, &r.Company, &r.Title, &r.Location, &r.Employment,
			&r.Pay, &r.URL, &posted, &r.ProfileHash, &r.Verdict, &r.Reason, &r.Score, &r.Labels, &r.Warning,
			&r.Fingerprint); err != nil {
			return nil, err
		}
		if posted != nil {
			r.PostedAt = *posted
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) SentBefore(ctx context.Context, fp string, since time.Time) (bool, error) {
	var found bool
	err := p.conn.QueryRow(ctx,
		`select exists(select 1 from jobs where fingerprint = $1 and sent_at is not null and sent_at > $2)`,
		fp, since).Scan(&found)
	return found, err
}

func (p *Postgres) MarkSent(ctx context.Context, id, messageID int64, at time.Time) error {
	_, err := p.conn.Exec(ctx, `update jobs set sent_at = $2, message_id = $3 where id = $1`, id, at, messageID)
	return err
}

func (p *Postgres) MarkDuplicate(ctx context.Context, id int64) error {
	_, err := p.conn.Exec(ctx, `update jobs set verdict = 'duplicate' where id = $1`, id)
	return err
}

func (p *Postgres) SetFeedback(ctx context.Context, id int64, kind string, at time.Time) error {
	_, err := p.conn.Exec(ctx, `update jobs set feedback = $2, feedback_at = $3 where id = $1`, id, kind, at)
	return err
}

func (p *Postgres) State(ctx context.Context, key string) (string, error) {
	var v string
	err := p.conn.QueryRow(ctx, `select v from state where k = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (p *Postgres) SetState(ctx context.Context, key, value string) error {
	_, err := p.conn.Exec(ctx,
		`insert into state (k, v) values ($1, $2) on conflict (k) do update set v = excluded.v, updated_at = now()`,
		key, value)
	return err
}
