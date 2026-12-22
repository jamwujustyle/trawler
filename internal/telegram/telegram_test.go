package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jamwujustyle/trawler/internal/run"
	"github.com/jamwujustyle/trawler/internal/store"
)

const token = "123:secret-token"

type call struct {
	method string
	params map[string]any
}

func fakeAPI(t *testing.T, results map[string]string) (*Bot, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		body, _ := io.ReadAll(r.Body)
		var params map[string]any
		_ = json.Unmarshal(body, &params)
		calls = append(calls, call{method, params})
		res, ok := results[method]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"ok":false,"description":"Bad Request: query is too old, token ` + token + `"}`))
			return
		}
		w.Write([]byte(`{"ok":true,"result":` + res + `}`))
	}))
	t.Cleanup(srv.Close)
	b := NewBot(token)
	b.Base = srv.URL
	return b, &calls
}

func TestSendFormatsAndEscapes(t *testing.T) {
	bot, calls := fakeAPI(t, map[string]string{"sendMessage": `{"message_id":77,"chat":{"id":5}}`})
	n := &Notifier{Bot: bot, ChatID: 5}
	rec := store.Record{
		ID: 9, Title: "Senior <Full-Stack> & DevOps", Company: "A&B", Location: "Worldwide", Employment: "contract",
		Pay: "USD 40–60 per hour", Labels: []string{"stack: react, go", "worldwide"}, Warning: "Work US Eastern hours",
		URL: "https://x.test/a?b=1&c=2", Via: "Remotive", Score: 12, PostedAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
	}
	id, err := n.Send(context.Background(), rec)
	if err != nil || id != 77 {
		t.Fatalf("Send = %d, %v", id, err)
	}
	p := (*calls)[0].params
	text := p["text"].(string)
	for _, want := range []string{
		"<b>Senior &lt;Full-Stack&gt; &amp; DevOps</b>", "A&amp;B · Worldwide · contract", "💰 USD 40–60 per hour",
		`<a href="https://x.test/a?b=1&amp;c=2">Open posting</a> · via Remotive · posted Dec 20 · score 12`, "⚠️ <i>Work US Eastern hours</i>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("message lacks %q:\n%s", want, text)
		}
	}
	kb, _ := json.Marshal(p["reply_markup"])
	if !strings.Contains(string(kb), `"callback_data":"a:9"`) || !strings.Contains(string(kb), `"callback_data":"w:9"`) {
		t.Errorf("keyboard %s", kb)
	}
}

func TestFeedbackFiltersAndAdvancesOffset(t *testing.T) {
	bot, _ := fakeAPI(t, map[string]string{"getUpdates": `[
		{"update_id":10,"callback_query":{"id":"c1","data":"a:9","message":{"message_id":77,"chat":{"id":5}}}},
		{"update_id":11,"callback_query":{"id":"c2","data":"s:9","message":{"message_id":78,"chat":{"id":666}}}},
		{"update_id":12,"callback_query":{"id":"c3","data":"bogus","message":{"message_id":79,"chat":{"id":5}}}},
		{"update_id":13,"message":{"message_id":80,"chat":{"id":5},"text":"hi"}}]`})
	n := &Notifier{Bot: bot, ChatID: 5}
	fbs, next, err := n.Feedback(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if next != 14 || len(fbs) != 1 || fbs[0].JobID != 9 || fbs[0].Kind != "applied" || fbs[0].MessageID != 77 {
		t.Errorf("Feedback = %+v, next %d", fbs, next)
	}
}

func TestConfirmIgnoresExpiredCallbacksAndHidesToken(t *testing.T) {
	bot, calls := fakeAPI(t, map[string]string{"editMessageReplyMarkup": `true`})
	n := &Notifier{Bot: bot, ChatID: 5}
	if err := n.Confirm(context.Background(), runFeedback(9, "skip", 77)); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	last := (*calls)[len(*calls)-1].params
	kb, _ := json.Marshal(last["reply_markup"])
	if !strings.Contains(string(kb), "● 🙅 Not for me") {
		t.Errorf("chosen button not marked: %s", kb)
	}

	err := bot.Call(context.Background(), "sendMessage", map[string]any{}, nil)
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error %v leaks the token or is missing", err)
	}
}

func runFeedback(id int64, kind string, msg int64) run.Feedback {
	return run.Feedback{JobID: id, Kind: kind, MessageID: msg, CallbackID: "cb"}
}
