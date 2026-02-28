package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"apilot/internal/types"
)

const (
	openAIResponsesURL = "https://api.openai.com/v1/responses"
	defaultTimeout     = 10 * time.Second
)

type Classifier struct {
	apiKey     string
	httpClient *http.Client
}

func New(apiKey string) *Classifier {
	return &Classifier{
		apiKey: strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
	}
}

func (c *Classifier) Classify(ctx context.Context, cs *types.ChangeSet) error {
	if cs == nil {
		return fmt.Errorf("changeset cannot be nil")
	}
	if len(cs.Modified) == 0 && len(cs.Deleted) == 0 {
		cs.IsBreaking = false
		cs.Reason = "Only additive route changes detected."
		return nil
	}
	if c.apiKey == "" {
		cs.IsBreaking = true
		cs.Reason = "Unable to classify automatically (missing OPENAI_API_KEY); treat as potentially breaking."
		return nil
	}

	prompt := c.buildPrompt(*cs)
	reqBody := map[string]any{
		"model": "gpt-4o",
		"input": prompt,
	}

	b, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal openai request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openAIResponsesURL, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("create openai request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call openai api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("openai api status: %d", resp.StatusCode)
	}

	var parsed map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return fmt.Errorf("decode openai response: %w", err)
	}

	text := extractOutputText(parsed)
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("openai returned empty classification")
	}

	lower := strings.ToLower(text)
	cs.IsBreaking = strings.Contains(lower, "yes")
	cs.Reason = text
	return nil
}

func (c *Classifier) buildPrompt(cs types.ChangeSet) string {
	var lines []string
	for _, m := range cs.Modified {
		lines = append(lines, fmt.Sprintf("MODIFIED %s %s", m.After.Method, m.After.Path))
		for _, d := range m.Diff {
			lines = append(lines, "- "+d)
		}
	}
	for _, d := range cs.Deleted {
		lines = append(lines, fmt.Sprintf("DELETED %s %s", d.Method, d.Path))
	}

	return strings.Join([]string{
		"Given these API changes, is this a breaking change for existing API consumers?",
		"Answer strictly in this format: yes|no: <one sentence reason>.",
		"Changes:",
		strings.Join(lines, "\n"),
	}, "\n")
}

func extractOutputText(parsed map[string]any) string {
	if direct, ok := parsed["output_text"].(string); ok {
		return strings.TrimSpace(direct)
	}

	output, ok := parsed["output"].([]any)
	if !ok {
		return ""
	}
	for _, o := range output {
		obj, ok := o.(map[string]any)
		if !ok {
			continue
		}
		content, ok := obj["content"].([]any)
		if !ok {
			continue
		}
		for _, c := range content {
			m, ok := c.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
				return strings.TrimSpace(t)
			}
		}
	}
	return ""
}
