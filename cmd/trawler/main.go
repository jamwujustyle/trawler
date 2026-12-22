package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/profile"
	"github.com/jamwujustyle/trawler/internal/run"
	"github.com/jamwujustyle/trawler/internal/source"
	"github.com/jamwujustyle/trawler/internal/store"
	"github.com/jamwujustyle/trawler/internal/telegram"
)

const usage = `trawler finds remote contract jobs and sends matches to Telegram.

Usage:
  trawler run       fetch, filter, store in DATABASE_URL and send to Telegram
  trawler preview   fetch and filter, then print matches here; stores and sends nothing
  trawler chat-id   print the chat IDs that have messaged your bot

Flags (all commands):
  -profile path     profile file (default profile.yaml, then profile.example.yaml);
                    the TRAWLER_PROFILE variable overrides it
  -companies path   company list (default companies.yaml)

Preview flags:
  -rejects          also print rejected postings with their reasons
  -only text        only use sources whose ID contains text, e.g. -only ashby

Environment for run: DATABASE_URL, TELEGRAM_BOT_TOKEN, TELEGRAM_CHAT_ID.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	profilePath := fs.String("profile", "", "")
	companiesPath := fs.String("companies", "companies.yaml", "")
	rejects := fs.Bool("rejects", false, "")
	only := fs.String("only", "", "")
	_ = fs.Parse(os.Args[2:])

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	var err error
	switch cmd {
	case "run":
		err = runCmd(ctx, log, *profilePath, *companiesPath)
	case "preview":
		err = previewCmd(ctx, log, *profilePath, *companiesPath, *rejects, *only)
	case "chat-id":
		err = chatIDCmd(ctx)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Error(cmd+" failed", "err", err)
		os.Exit(1)
	}
}

func loadProfile(path string) (*profile.Profile, error) {
	paths := []string{"profile.yaml", "profile.example.yaml"}
	if path != "" {
		paths = []string{path}
	}
	p, _, err := profile.Load(paths...)
	return p, err
}

func sources(profilePath, companiesPath string) (*profile.Profile, []source.Source, error) {
	p, err := loadProfile(profilePath)
	if err != nil {
		return nil, nil, err
	}
	companies, err := source.LoadCompanies(companiesPath)
	if err != nil {
		return nil, nil, err
	}
	srcs, err := source.All(source.NewClient(), companies, p)
	return p, srcs, err
}

func runCmd(ctx context.Context, log *slog.Logger, profilePath, companiesPath string) error {
	p, srcs, err := sources(profilePath, companiesPath)
	if err != nil {
		return err
	}
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	chatID, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID")), 10, 64)
	if token == "" || err != nil {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN and a numeric TELEGRAM_CHAT_ID are required")
	}
	db, err := store.OpenPostgres(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()

	notifier := &telegram.Notifier{Bot: telegram.NewBot(token), ChatID: chatID}
	r := &run.Runner{
		Sources:   srcs,
		Store:     db,
		Notify:    notifier,
		Profile:   p,
		Log:       log,
		Parallel:  6,
		SendPause: 1100 * time.Millisecond,
	}
	first, err := db.State(ctx, "first_run_done")
	if err != nil {
		return err
	}
	sum, err := r.Run(ctx)
	// This log is public on a public repository, so it carries counts and
	// source IDs only, never postings or profile values.
	log.Info("run finished",
		"sources", sum.Sources, "skipped_by_interval", sum.Skipped, "failed", strings.Join(sum.Failed, ","),
		"fetched", sum.Fetched, "new", sum.New, "matched", sum.Matched, "rejected", sum.Rejected,
		"deferred", sum.Deferred, "sent", sum.Sent, "duplicates", sum.Duplicates, "feedback", sum.Feedback,
		"reject_reasons", strings.Join(sum.Reasons(), " "))
	if err != nil {
		return err
	}
	if first == "" {
		msg := fmt.Sprintf("trawler is connected. First run: %d postings checked, %d matched. "+
			"Up to %d matches arrive per run; tap the buttons under each one, and the next run records your choice.",
			sum.New, sum.Matched, p.MaxPerRun)
		if err := notifier.Notice(ctx, msg); err != nil {
			return err
		}
		return db.SetState(ctx, "first_run_done", time.Now().UTC().Format(time.RFC3339))
	}
	return nil
}

func previewCmd(ctx context.Context, log *slog.Logger, profilePath, companiesPath string, rejects bool, only string) error {
	p, srcs, err := sources(profilePath, companiesPath)
	if err != nil {
		return err
	}
	if only != "" {
		var kept []source.Source
		for _, s := range srcs {
			if strings.Contains(s.ID(), only) {
				kept = append(kept, s)
			}
		}
		srcs = kept
	}
	out := os.Stdout
	var matches []store.Record
	r := &run.Runner{
		Sources:         srcs,
		Store:           store.NewMemory(),
		Profile:         p,
		Log:             log,
		Parallel:        6,
		IgnoreIntervals: true,
		DetailLimit:     1000,
		OnEvaluated: func(j job.Job, rec store.Record) {
			if rec.Verdict == store.VerdictMatch {
				matches = append(matches, rec)
			} else if rejects {
				fmt.Fprintf(out, "  - %-40s %s | %s | %s\n", job.Truncate(rec.Reason, 40), job.Truncate(j.Title, 70), job.Truncate(j.Company, 25), job.Truncate(j.Location, 40))
			}
		},
	}
	sum, err := r.Run(ctx)
	if err != nil {
		return err
	}
	printMatches(out, matches)
	fmt.Fprintf(out, "\n%d sources (%d failed: %s), %d postings, %d matched, %d rejected, %d deferred\nreject reasons: %s\n",
		sum.Sources, len(sum.Failed), strings.Join(sum.Failed, ", "), sum.Fetched, sum.Matched, sum.Rejected, sum.Deferred,
		strings.Join(sum.Reasons(), " "))
	return nil
}

// printMatches lists matches best first and, like a real run, shows a
// reposted role once.
func printMatches(out io.Writer, recs []store.Record) {
	sortRecords(recs)
	seen := map[string]bool{}
	var unique []store.Record
	for _, r := range recs {
		if !seen[r.Fingerprint] {
			seen[r.Fingerprint] = true
			unique = append(unique, r)
		}
	}
	fmt.Fprintf(out, "\n=== %d matches (%d reposts hidden) ===\n", len(unique), len(recs)-len(unique))
	for _, r := range unique {
		fmt.Fprintf(out, "\n[%d] %s — %s\n    %s | %s | %s\n    %s\n", r.Score, r.Title, r.Company, r.Location, r.Employment, r.Pay, strings.Join(r.Labels, " · "))
		if r.Warning != "" {
			fmt.Fprintf(out, "    ⚠ %s\n", r.Warning)
		}
		fmt.Fprintf(out, "    %s (via %s)\n", r.URL, r.Via)
	}
}

func sortRecords(recs []store.Record) {
	for i := 1; i < len(recs); i++ {
		for j := i; j > 0 && recs[j].Score > recs[j-1].Score; j-- {
			recs[j], recs[j-1] = recs[j-1], recs[j]
		}
	}
}

func chatIDCmd(ctx context.Context) error {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN is not set")
	}
	ups, err := telegram.NewBot(token).Updates(ctx, 0, "message")
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, u := range ups {
		if u.Message == nil || seen[u.Message.Chat.ID] {
			continue
		}
		seen[u.Message.Chat.ID] = true
		c := u.Message.Chat
		fmt.Printf("%d\t%s\t%s %s\n", c.ID, c.Type, c.FirstName, c.Title)
	}
	if len(seen) == 0 {
		fmt.Println("No messages yet. Send any message to your bot in Telegram, then run this again.")
	}
	return nil
}
