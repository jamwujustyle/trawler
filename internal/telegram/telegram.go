package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Bot struct {
	Token string
	Base  string
	HTTP  *http.Client
}

func NewBot(token string) *Bot {
	return &Bot{Token: token, Base: "https://api.telegram.org", HTTP: &http.Client{Timeout: 30 * time.Second}}
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// Call posts to a Bot API method. Errors never contain the token, because
// the request URL does.
func (b *Bot) Call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.Base+"/bot"+b.Token+"/"+method, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("telegram %s: bad request", method)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := b.HTTP.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return fmt.Errorf("telegram %s: %s", method, b.scrub(err.Error()))
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("telegram %s: %s", method, b.scrub(err.Error()))
		}
		var r apiResponse
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("telegram %s: status %d", method, resp.StatusCode)
		}
		if r.OK {
			if out != nil {
				return json.Unmarshal(r.Result, out)
			}
			return nil
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 && r.Parameters.RetryAfter > 0 && r.Parameters.RetryAfter <= 60 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(r.Parameters.RetryAfter) * time.Second):
			}
			continue
		}
		return &APIError{Method: method, Status: resp.StatusCode, Description: b.scrub(r.Description)}
	}
}

func (b *Bot) scrub(s string) string {
	if b.Token == "" {
		return s
	}
	return strings.ReplaceAll(s, b.Token, "<token>")
}

type APIError struct {
	Method      string
	Status      int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Status, e.Description)
}

type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type Keyboard struct {
	Rows [][]Button `json:"inline_keyboard"`
}

type Message struct {
	ID   int64 `json:"message_id"`
	Chat struct {
		ID        int64  `json:"id"`
		Type      string `json:"type"`
		Title     string `json:"title"`
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	} `json:"chat"`
	Text string `json:"text"`
}

type Update struct {
	ID       int64    `json:"update_id"`
	Message  *Message `json:"message"`
	Callback *struct {
		ID      string   `json:"id"`
		Data    string   `json:"data"`
		Message *Message `json:"message"`
	} `json:"callback_query"`
}

func (b *Bot) SendMessage(ctx context.Context, chatID int64, html string, kb *Keyboard) (int64, error) {
	params := map[string]any{
		"chat_id":              chatID,
		"text":                 html,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]any{"is_disabled": true},
	}
	if kb != nil {
		params["reply_markup"] = kb
	}
	var m Message
	if err := b.Call(ctx, "sendMessage", params, &m); err != nil {
		return 0, err
	}
	return m.ID, nil
}

func (b *Bot) Updates(ctx context.Context, offset int64, kinds ...string) ([]Update, error) {
	params := map[string]any{"offset": offset, "timeout": 0, "limit": 100}
	if len(kinds) > 0 {
		params["allowed_updates"] = kinds
	}
	var ups []Update
	err := b.Call(ctx, "getUpdates", params, &ups)
	return ups, err
}

func (b *Bot) AnswerCallback(ctx context.Context, id, text string) error {
	return b.Call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

func (b *Bot) EditKeyboard(ctx context.Context, chatID, messageID int64, kb *Keyboard) error {
	return b.Call(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id": chatID, "message_id": messageID, "reply_markup": kb,
	}, nil)
}
