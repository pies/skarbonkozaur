// Package ai asks Claude, with the user's own API key, what unknown businesses and products are and where they belong,
// and what to call bank accounts. Only names are sent: no amounts, dates, account numbers or transfer titles.
package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Models are those to choose from; the first unless the user picks another (small, fast and cheap).
var Models = []string{"claude-haiku-5-5", "claude-opus-5-5"}

// Brain answers in JSON of the given schema. Tests give their own.
type Brain interface {
	Answer(system, user string, schema map[string]any) (string, error)
}

// Why says why Claude didn't answer, to tell the user.
type Why int

const (
	WhyOther Why = iota
	WhyKey
	WhyBusy
	WhyOffline
)

// Error is Claude not answering.
type Error struct {
	Why Why
	Err error
}

func (e *Error) Error() string {
	switch e.Why {
	case WhyKey:
		return "Claude nie przyjął klucza API"
	case WhyBusy:
		return "Claude jest zajęty, spróbuj później"
	case WhyOffline:
		return "nie ma połączenia z Claude'em"
	}
	return "Claude: " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// Claude is the Claude API with the user's key.
type Claude struct {
	client anthropic.Client
	model  string
}

// New is Claude with a key and model ("" for the first of Models).
func New(key, model string) *Claude {
	if model == "" {
		model = Models[0]
	}
	return &Claude{anthropic.NewClient(option.WithAPIKey(strings.TrimSpace(key)), option.WithRequestTimeout(3*time.Minute)), model}
}

func (c *Claude) Answer(system, user string, schema map[string]any) (string, error) {
	r, err := c.client.Messages.New(context.Background(), anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: 16000,
		// The tree and the instructions are the same for every batch.
		System: []anthropic.TextBlockParam{{Text: system, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(user))},
	})
	if err != nil {
		var api *anthropic.Error
		if errors.As(err, &api) {
			switch {
			case api.StatusCode == 401 || api.StatusCode == 403:
				return "", &Error{WhyKey, err}
			case api.StatusCode == 429 || api.StatusCode == 529 || api.StatusCode >= 500:
				return "", &Error{WhyBusy, err}
			}
			return "", &Error{WhyOther, err}
		}
		return "", &Error{WhyOffline, err}
	}
	if r.StopReason != anthropic.StopReasonEndTurn {
		return "", &Error{WhyOther, fmt.Errorf("stopped: %s", r.StopReason)}
	}
	var b strings.Builder
	for _, block := range r.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String(), nil
}

// schema helpers
func typ(t string) map[string]any { return map[string]any{"type": t} }

func obj(names []string, fields ...map[string]any) map[string]any {
	props := map[string]any{}
	for i, n := range names {
		props[n] = fields[i]
	}
	return map[string]any{"type": "object", "properties": props, "required": names, "additionalProperties": false}
}

func array(items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items}
}
