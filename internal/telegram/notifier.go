package telegram

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/run"
	"github.com/jamwujustyle/trawler/internal/store"
)

// Notifier sends matches to one chat and reads presses on their buttons.
// Nothing listens between runs, so presses are read at the start of the
// next run; Telegram keeps them for 24 hours.
type Notifier struct {
	Bot    *Bot
	ChatID int64
}

var choices = []struct{ code, kind, label string }{
	{"a", "applied", "✅ Applied"},
	{"s", "skip", "🙅 Not for me"},
	{"w", "wrong", "⚠️ Wrong match"},
}

func Buttons(jobID int64, chosen string) *Keyboard {
	row := make([]Button, 0, len(choices))
	for _, c := range choices {
		label := c.label
		if c.kind == chosen {
			label = "● " + label
		}
		row = append(row, Button{Text: label, Data: c.code + ":" + strconv.FormatInt(jobID, 10)})
	}
	return &Keyboard{Rows: [][]Button{row}}
}

func parseChoice(data string) (string, int64, bool) {
	code, idText, ok := strings.Cut(data, ":")
	if !ok {
		return "", 0, false
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		return "", 0, false
	}
	for _, c := range choices {
		if c.code == code {
			return c.kind, id, true
		}
	}
	return "", 0, false
}

func Format(r store.Record) string {
	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\n", esc(r.Title))
	meta := []string{esc(r.Company)}
	if r.Location != "" {
		meta = append(meta, esc(job.Truncate(r.Location, 80)))
	}
	if r.Employment != "" {
		meta = append(meta, esc(r.Employment))
	}
	b.WriteString(strings.Join(meta, " · ") + "\n")
	if r.Pay != "" {
		fmt.Fprintf(&b, "💰 %s\n", esc(r.Pay))
	}
	if len(r.Labels) > 0 {
		fmt.Fprintf(&b, "🔎 %s\n", esc(strings.Join(r.Labels, " · ")))
	}
	if r.Warning != "" {
		fmt.Fprintf(&b, "⚠️ <i>%s</i>\n", esc(r.Warning))
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, `<a href="%s">Open posting</a> · via %s`, esc(r.URL), esc(r.Via))
	if !r.PostedAt.IsZero() {
		fmt.Fprintf(&b, " · posted %s", r.PostedAt.Format("Jan 2"))
	}
	fmt.Fprintf(&b, " · score %d", r.Score)
	return b.String()
}

func (n *Notifier) Send(ctx context.Context, r store.Record) (int64, error) {
	return n.Bot.SendMessage(ctx, n.ChatID, Format(r), Buttons(r.ID, ""))
}

func (n *Notifier) Notice(ctx context.Context, text string) error {
	_, err := n.Bot.SendMessage(ctx, n.ChatID, html.EscapeString(text), nil)
	return err
}

func (n *Notifier) Feedback(ctx context.Context, offset int64) ([]run.Feedback, int64, error) {
	ups, err := n.Bot.Updates(ctx, offset, "callback_query")
	if err != nil {
		return nil, offset, err
	}
	next := offset
	var out []run.Feedback
	for _, u := range ups {
		next = max(next, u.ID+1)
		cb := u.Callback
		if cb == nil || cb.Message == nil || cb.Message.Chat.ID != n.ChatID {
			continue
		}
		kind, id, ok := parseChoice(cb.Data)
		if !ok {
			continue
		}
		out = append(out, run.Feedback{JobID: id, Kind: kind, MessageID: cb.Message.ID, CallbackID: cb.ID})
	}
	return out, next, nil
}

// Confirm marks the chosen button. Answering the press usually fails by
// now because callbacks expire within minutes, so that error is ignored.
func (n *Notifier) Confirm(ctx context.Context, f run.Feedback) error {
	_ = n.Bot.AnswerCallback(ctx, f.CallbackID, "Saved")
	err := n.Bot.EditKeyboard(ctx, n.ChatID, f.MessageID, Buttons(f.JobID, f.Kind))
	var apiErr *APIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "not modified") {
		return nil
	}
	return err
}
