package ai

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
)

const (
	maxReply   = 1 << 20 // bytes of an answer that are read
	maxMessage = 200     // characters of an error message that are kept
)

// httpClient does not follow redirects, so a key or a report never goes to an
// address the user did not configure.
var httpClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// complete sends one chat completion request in the OpenAI style.
func complete(ctx context.Context, p Provider, system, user string) (string, error) {
	u, err := url.Parse(p.BaseURL)
	if err != nil {
		return "", errors.New("invalid base URL")
	}
	// Both ".../v1" and ".../v1/chat/completions" work.
	if !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/chat/completions") {
		u = u.JoinPath("chat", "completions")
	}
	body, err := json.Marshal(map[string]any{"model": p.Model,
		"messages": []message{{"system", system}, {"user", user}}})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return "", errors.New("invalid base URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", transportError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return "", transportError(err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d %s", resp.StatusCode, hide(string(data), p.APIKey))
	}
	if len(data) > maxReply {
		return "", errors.New("the answer is too large")
	}
	return parseReply(data, p.APIKey)
}

func parseReply(data []byte, key string) (string, error) {
	var reply struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return "", errors.New("the answer is not the expected JSON")
	}
	// Some services report errors with status 200.
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		return "", errors.New("service error: " + hide(string(reply.Error), key))
	}
	if len(reply.Choices) == 0 {
		return "", errors.New("the answer has no choices")
	}
	choice := reply.Choices[0]
	if choice.FinishReason == "length" {
		return "", errors.New("the answer was cut off")
	}
	// The content is a string, or a list of parts.
	var text string
	if json.Unmarshal(choice.Message.Content, &text) != nil {
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(choice.Message.Content, &parts) == nil {
			for _, part := range parts {
				text += part.Text
			}
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("the answer is empty")
	}
	return text, nil
}

// transportError drops the URL, which may hold a key, from a network error.
func transportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("timed out")
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("could not connect: %w", urlErr.Err)
	}
	return err
}

// hide removes the key from a service message and then shortens it.
func hide(text, key string) string {
	if key != "" {
		text = strings.ReplaceAll(text, key, "[hidden]")
	}
	if runes := []rune(text); len(runes) > maxMessage {
		return string(runes[:maxMessage]) + "..."
	}
	return text
}
