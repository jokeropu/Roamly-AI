// Package agentclient calls the private Python agent service.
package agentclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/jokeropu/roamly-ai/backend/internal/tracing"
)

const maxLine = 4 << 20

type Client struct {
	URL   string
	Token string
	HTTP  *http.Client
}

type Resume struct {
	QuestionID string `json:"question_id"`
	Answer     string `json:"answer"`
}

// Revise asks for a change to the plan that an earlier run made.
type Revise struct {
	BaseRunID string `json:"base_run_id"`
	Change    string `json:"change"`
}

// Preferences are the traveller's saved wishes. The agent service lets the request itself win over them.
type Preferences struct {
	HomeCity string   `json:"home_city"`
	Needs    []string `json:"needs"`
}

type Request struct {
	RequestText string       `json:"request_text"`
	Preferences *Preferences `json:"preferences,omitempty"`
	Revise      *Revise      `json:"revise,omitempty"`
	Resume      *Resume      `json:"resume,omitempty"`
}

type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// Forget deletes everything saved for a run. Repeating it is harmless.
func (c *Client) Forget(ctx context.Context, runID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.URL+"/internal/runs/"+runID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("agent service answered %d", res.StatusCode)
	}
	return nil
}

// Execute starts or continues a run and passes each streamed event to handle.
func (c *Client) Execute(ctx context.Context, runID string, in Request, handle func(Event) error) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/internal/runs/"+runID+"/execute", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", runID)
	tracing.Send(ctx, req.Header)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("agent service answered %d: %s", res.StatusCode, msg)
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return fmt.Errorf("bad event from agent service: %w", err)
		}
		if ev.Type == "" {
			return errors.New("event from agent service has no type")
		}
		if len(ev.Data) == 0 {
			ev.Data = json.RawMessage(`{}`)
		}
		if err := handle(ev); err != nil {
			return err
		}
	}
	return sc.Err()
}
