// Package mail sends the few emails that accounts need.
package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Message struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	Link    string `json:"link"`
	Button  string `json:"-"`
	After   string `json:"-"` // a last line under the button
}

type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Brevo sends through Brevo's web API. Free hosts often block the ports that ordinary mail needs.
type Brevo struct {
	Key  string
	From string
	URL  string // for tests
	HTTP *http.Client
}

func (b *Brevo) Send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		"sender":      map[string]string{"name": "Roamly AI", "email": b.From},
		"to":          []map[string]string{{"email": m.To}},
		"subject":     m.Subject,
		"textContent": m.Text + "\n\n" + m.Link + "\n\n" + m.After,
		"htmlContent": page(m),
	})
	if err != nil {
		return err
	}
	url := b.URL
	if url == "" {
		url = "https://api.brevo.com/v3/smtp/email"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("api-key", b.Key)
	req.Header.Set("Content-Type", "application/json")
	res, err := b.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		// Brevo explains a refusal here, such as a server address that is not allowed yet.
		why, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("send email: status %d: %s", res.StatusCode, why)
	}
	return nil
}

func page(m Message) string {
	e := html.EscapeString
	return `<!doctype html><html><body style="margin:0;padding:32px 16px;background:#f3f5f1;font-family:Arial,sans-serif;color:#17251f">
<div style="max-width:480px;margin:0 auto;background:#ffffff;border-radius:16px;padding:32px">
<p style="margin:0 0 24px;font-weight:bold;font-size:18px">Roamly AI</p>
<p style="margin:0 0 24px;font-size:16px;line-height:1.5">` + strings.ReplaceAll(e(m.Text), "\n", "<br>") + `</p>
<p style="margin:0 0 24px"><a href="` + e(m.Link) + `" style="display:inline-block;background:#0b5d4b;color:#ffffff;text-decoration:none;font-weight:bold;padding:13px 22px;border-radius:10px">` + e(m.Button) + `</a></p>
<p style="margin:0;font-size:13px;line-height:1.5;color:#5b6b63">` + e(m.After) + `</p>
</div></body></html>`
}

// Box keeps emails in memory instead of sending them, for local testing.
type Box struct {
	mu   sync.Mutex
	last []Message
}

func (b *Box) Send(_ context.Context, m Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.last = append(b.last, m); len(b.last) > 50 {
		b.last = b.last[1:]
	}
	return nil
}

// To lists the emails for one address, newest first.
func (b *Box) To(address string) []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []Message{}
	for i := len(b.last) - 1; i >= 0; i-- {
		if b.last[i].To == address {
			out = append(out, b.last[i])
		}
	}
	return out
}
