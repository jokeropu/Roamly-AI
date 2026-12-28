package mail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrevo(t *testing.T) {
	status := 201
	var got struct {
		Sender struct{ Email string }
		To     []struct{ Email string }
		HTML   string `json:"htmlContent"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "k" {
			t.Error("the key is missing")
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		w.Write([]byte(`{"message":"unrecognised IP address"}`))
	}))
	defer srv.Close()
	b := &Brevo{Key: "k", From: "app@x.test", URL: srv.URL, HTTP: srv.Client()}
	m := Message{To: "a@x.test", Text: "<b>Hi</b>", Link: "https://x.test/reset#abc", Button: "Go"}
	if err := b.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got.Sender.Email != "app@x.test" || got.To[0].Email != "a@x.test" || strings.Contains(got.HTML, "<b>Hi") || !strings.Contains(got.HTML, m.Link) {
		t.Errorf("sent %+v", got)
	}
	status = 401
	if err := b.Send(context.Background(), m); err == nil || !strings.Contains(err.Error(), "unrecognised IP") {
		t.Errorf("a refusal gave %v", err)
	}
}
