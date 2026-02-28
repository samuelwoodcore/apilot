package extractor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"apilot/internal/types"
)

const (
	defaultOpenAIEndpoint = "https://api.openai.com/v1/responses"
	defaultOpenAIModel    = "gpt-4.1-mini"
	defaultOpenAITask     = "generate"
	defaultProvider       = "openai"
)

type Extractor struct {
	apiKey     string
	endpoint   string
	model      string
	task       string
	provider   string
	docMode    string
	docModel   string
	docAPIKey  string
	debug      bool
	debugLogf  func(format string, args ...any)
	httpClient *http.Client
	parsers    []Parser
	statsMu    sync.RWMutex
	stats      AIStats
}

type AIStats struct {
	Attempts  int
	Successes int
	Failures  int
	LastError string
}

func New(apiKey string) *Extractor {
	return &Extractor{
		apiKey:     strings.TrimSpace(apiKey),
		endpoint:   defaultOpenAIEndpoint,
		model:      defaultOpenAIModel,
		task:       defaultOpenAITask,
		provider:   defaultProvider,
		docMode:    "off",
		docModel:   defaultOpenAIModel,
		docAPIKey:  "",
		httpClient: &http.Client{
			// Timeout: defaultTimeout,
		},
		parsers:   DefaultParsers(),
		debugLogf: func(string, ...any) {},
	}
}

func (e *Extractor) SetEndpoint(endpoint string) {
	if strings.TrimSpace(endpoint) != "" {
		e.endpoint = endpoint
	}
}

func (e *Extractor) SetParsers(parsers []Parser) {
	if len(parsers) > 0 {
		e.parsers = parsers
	}
}

func (e *Extractor) SetModel(model string) {
	if strings.TrimSpace(model) != "" {
		e.model = strings.TrimSpace(model)
	}
}

func (e *Extractor) SetTask(task string) {
	if strings.TrimSpace(task) != "" {
		e.task = strings.TrimSpace(task)
	}
}

func (e *Extractor) SetProvider(provider string) {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch p {
	case "pioneer", "openai":
		e.provider = p
	default:
		e.provider = defaultProvider
	}
}

func (e *Extractor) SetDebug(enabled bool) {
	e.debug = enabled
}

func (e *Extractor) SetDebugLogger(logf func(format string, args ...any)) {
	if logf == nil {
		e.debugLogf = func(string, ...any) {}
		return
	}
	e.debugLogf = logf
}

func (e *Extractor) SetDocMode(mode string) {
	e.docMode = strings.ToLower(strings.TrimSpace(mode))
}

func (e *Extractor) SetDocModel(model string) {
	if strings.TrimSpace(model) != "" {
		e.docModel = strings.TrimSpace(model)
	}
}

func (e *Extractor) SetDocAPIKey(key string) {
	e.docAPIKey = strings.TrimSpace(key)
}

func (e *Extractor) Stats() AIStats {
	e.statsMu.RLock()
	defer e.statsMu.RUnlock()
	return e.stats
}

func (e *Extractor) ExtractRoutes(ctx context.Context, filePath string, content []byte) ([]types.Route, error) {
	if len(content) == 0 {
		return nil, nil
	}

	localRoutes := e.extractWithParsers(filePath, content)
	routes := localRoutes
	if e.apiKey != "" && len(localRoutes) == 0 && likelyRouteContent(filePath, content) {
		aiRoutes, err := e.extractWithAI(ctx, filePath, string(content))
		if err == nil && len(aiRoutes) > 0 {
			routes = mergeRoutes(localRoutes, aiRoutes)
		}
	}
	if e.docsEnabled() && len(routes) > 0 {
		routes = e.enrichRouteDocs(ctx, filePath, content, routes)
	}
	return routes, nil
}

func (e *Extractor) docsEnabled() bool {
	return e.docMode == "deep" && strings.TrimSpace(e.docAPIKey) != ""
}

func (e *Extractor) extractWithAI(ctx context.Context, filePath, raw string) ([]types.Route, error) {
	switch e.provider {
	case "pioneer":
		return e.extractWithPioneer(ctx, filePath, raw)
	default:
		return e.extractWithOpenAI(ctx, filePath, raw)
	}
}

func likelyRouteContent(filePath string, content []byte) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	s := strings.ToLower(string(content))
	switch ext {
	case ".go":
		return strings.Contains(s, ".get(") ||
			strings.Contains(s, ".post(") ||
			strings.Contains(s, ".put(") ||
			strings.Contains(s, ".patch(") ||
			strings.Contains(s, ".delete(") ||
			strings.Contains(s, ".group(")
	case ".js", ".ts":
		return strings.Contains(s, ".get(") ||
			strings.Contains(s, ".post(") ||
			strings.Contains(s, ".put(") ||
			strings.Contains(s, ".patch(") ||
			strings.Contains(s, ".delete(") ||
			strings.Contains(s, "router.") ||
			strings.Contains(s, "app.")
	case ".py":
		return strings.Contains(s, "@app.get(") ||
			strings.Contains(s, "@app.post(") ||
			strings.Contains(s, "@router.get(") ||
			strings.Contains(s, "@router.post(") ||
			strings.Contains(s, "urlpatterns")
	default:
		return false
	}
}

func (e *Extractor) extractWithParsers(filePath string, content []byte) []types.Route {
	all := make([]types.Route, 0)
	for _, p := range e.parsers {
		if !p.MatchFile(filePath) {
			continue
		}
		all = append(all, p.Extract(filePath, content)...)
	}
	return dedupe(all)
}

func (e *Extractor) extractWithOpenAI(ctx context.Context, filePath, raw string) ([]types.Route, error) {
	if e.debug {
		e.debugLogf("ai extract start: file=%s", filePath)
	}
	e.statsMu.Lock()
	e.stats.Attempts++
	e.statsMu.Unlock()

	routes, err := e.extractWithOpenAIResponses(ctx, filePath, raw)
	if err == nil {
		if e.debug {
			e.debugLogf("ai extract success: file=%s routes=%d", filePath, len(routes))
		}
		e.statsMu.Lock()
		e.stats.Successes++
		e.stats.LastError = ""
		e.statsMu.Unlock()
		return routes, nil
	}
	e.statsMu.Lock()
	e.stats.Failures++
	e.stats.LastError = fmt.Sprintf("openai extraction failed: %v", err)
	e.statsMu.Unlock()
	if e.debug {
		e.debugLogf("ai extract failed: file=%s err=%v", filePath, err)
	}
	return nil, fmt.Errorf("openai extraction call failed: %v", err)
}

func (e *Extractor) extractWithPioneer(ctx context.Context, filePath, raw string) ([]types.Route, error) {
	if e.debug {
		e.debugLogf("pioneer extract start: file=%s", filePath)
	}
	e.statsMu.Lock()
	e.stats.Attempts++
	e.statsMu.Unlock()

	instruction := strings.Join([]string{
		"Extract HTTP API routes from the given code and return strictly valid JSON.",
		`Use this exact JSON shape: {"routes":[{"method":"","path":"","path_params":[],"query_params":[],"header_params":[],"body":[{"name":"","type":"","required":false,"example":null}],"response":[{"name":"","type":"","required":false,"example":null}],"auth":"","description":""}]}`,
		"Only include real API endpoints. If none found, return {\"routes\":[]}.",
	}, " ")
	messages := []map[string]string{
		{"role": "system", "content": instruction},
		{"role": "user", "content": "File: " + filePath + "\n\nCode:\n" + raw},
	}
	reqBody := map[string]any{
		"model_id":   e.model,
		"task":       fallbackString(strings.TrimSpace(e.task), "generate"),
		"messages":   messages,
		"max_tokens": 1800,
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal pioneer request: %w", err)
	}
	if e.debug {
		e.debugLogf("pioneer request: endpoint=%s model=%s body=%s", e.endpoint, e.model, string(b))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("create pioneer request: %w", err)
	}
	req.Header.Set("X-API-Key", e.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		e.failStats("pioneer extraction failed: %v", err)
		return nil, fmt.Errorf("call pioneer api: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.failStats("pioneer extraction failed: %v", err)
		return nil, fmt.Errorf("read pioneer response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e.debug {
			e.debugLogf("pioneer response error: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		e.failStats("pioneer extraction failed: status %d", resp.StatusCode)
		return nil, fmt.Errorf("pioneer status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if e.debug {
		e.debugLogf("pioneer response ok: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		e.failStats("pioneer extraction failed: %v", err)
		return nil, fmt.Errorf("decode pioneer response: %w", err)
	}
	routes := extractRoutesFromAny(parsed, filePath)
	if len(routes) == 0 {
		for _, candidate := range extractTextCandidates(parsed) {
			routes = extractRoutesFromJSONString(candidate, filePath)
			if len(routes) > 0 {
				break
			}
		}
	}
	if len(routes) == 0 {
		e.failStats("pioneer extraction failed: no routes found")
		return nil, fmt.Errorf("no routes found in pioneer response")
	}
	e.statsMu.Lock()
	e.stats.Successes++
	e.stats.LastError = ""
	e.statsMu.Unlock()
	return dedupe(routes), nil
}

func (e *Extractor) failStats(format string, args ...any) {
	e.statsMu.Lock()
	e.stats.Failures++
	e.stats.LastError = fmt.Sprintf(format, args...)
	e.statsMu.Unlock()
}

func (e *Extractor) enrichRouteDocs(ctx context.Context, filePath string, content []byte, routes []types.Route) []types.Route {
	updated := make([]types.Route, 0, len(routes))
	for _, route := range routes {
		doc, err := e.generateLifecycleDoc(ctx, filePath, content, route)
		if err != nil {
			if e.debug {
				e.debugLogf("lifecycle doc generation failed for %s %s: %v", route.Method, route.Path, err)
			}
			updated = append(updated, route)
			continue
		}
		if strings.TrimSpace(doc) != "" {
			if strings.TrimSpace(route.Description) == "" {
				route.Description = doc
			} else if !strings.Contains(route.Description, doc) {
				route.Description = route.Description + "\n\n" + doc
			}
		}
		updated = append(updated, route)
	}
	return updated
}

func (e *Extractor) generateLifecycleDoc(ctx context.Context, filePath string, content []byte, route types.Route) (string, error) {
	contextSnippet := endpointContextSnippet(content, route.LineNumber, 80, 160)
	prompt := strings.Join([]string{
		"Analyze this API endpoint implementation and document its lifecycle.",
		"Return concise markdown with these sections:",
		"## What this endpoint does",
		"## Execution flow",
		"## Side effects",
		"## Error handling",
		"## Response behavior",
		"Focus on concrete behavior from code (no generic filler).",
		fmt.Sprintf("Endpoint: %s %s", strings.ToUpper(route.Method), route.Path),
		"File: " + filePath,
		"Code snippet:",
		contextSnippet,
	}, "\n")
	body := map[string]any{
		"model":             e.docModel,
		"input":             prompt,
		"max_output_tokens": 700,
	}
	b, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshal doc request: %w", err)
	}
	if e.debug {
		e.debugLogf("doc request: model=%s endpoint=%s %s", e.docModel, route.Method, route.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, defaultOpenAIEndpoint, bytes.NewReader(b))
	if err != nil {
		return "", fmt.Errorf("create doc request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+e.docAPIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("call doc api: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read doc response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("doc api status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode doc response: %w", err)
	}
	text := extractOpenAIText(parsed)
	return strings.TrimSpace(text), nil
}

func endpointContextSnippet(content []byte, lineNumber, before, after int) string {
	lines := strings.Split(string(content), "\n")
	if len(lines) == 0 {
		return ""
	}
	if lineNumber <= 0 {
		if len(lines) > 220 {
			return strings.Join(lines[:220], "\n")
		}
		return strings.Join(lines, "\n")
	}
	idx := lineNumber - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(lines) {
		idx = len(lines) - 1
	}
	start := idx - before
	if start < 0 {
		start = 0
	}
	end := idx + after
	if end >= len(lines) {
		end = len(lines) - 1
	}
	return strings.Join(lines[start:end+1], "\n")
}

func extractOpenAIText(parsed map[string]any) string {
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

func (e *Extractor) extractWithOpenAIResponses(ctx context.Context, filePath, raw string) ([]types.Route, error) {
	instruction := strings.Join([]string{
		"Extract HTTP API routes from the given code and return strictly valid JSON only.",
		`Use this exact JSON shape: {"routes":[{"method":"","path":"","path_params":[],"query_params":[],"header_params":[],"body":[{"name":"","type":"","required":false,"example":null}],"response":[{"name":"","type":"","required":false,"example":null}],"auth":"","description":""}]}`,
		"Important: for every body and response field, provide a context-aware non-empty example value.",
		"Never return empty string examples for meaningful keys. Infer realistic values from field names and project context.",
		"Examples: email -> john.doe@example.com, phone -> +1-202-555-0147, city -> New York, country -> USA, zip -> 10001.",
		"Only include real API endpoints. If none found, return {\"routes\":[]}.",
	}, " ")
	input := strings.Join([]string{
		instruction,
		"File: " + filePath,
		"Code:",
		raw,
	}, "\n\n")

	reqBody := map[string]any{
		"model":             e.model,
		"input":             input,
		"max_output_tokens": 1800,
	}

	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal openai extraction request: %w", err)
	}
	if e.debug {
		e.debugLogf("ai request: endpoint=%s model=%s body=%s", e.endpoint, e.model, string(b))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("create openai extraction request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call openai extraction api: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read openai extraction response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e.debug {
			e.debugLogf("ai response error: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return nil, fmt.Errorf("openai extraction status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if e.debug {
		e.debugLogf("ai response ok: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode openai extraction response: %w", err)
	}

	routes := extractRoutesFromAny(parsed, filePath)
	if len(routes) > 0 {
		return dedupe(routes), nil
	}
	for _, candidate := range extractTextCandidates(parsed) {
		routes := extractRoutesFromJSONString(candidate, filePath)
		if len(routes) > 0 {
			return dedupe(routes), nil
		}
	}
	return nil, fmt.Errorf("no routes found in openai extraction response")
}

func extractRoutesFromAny(parsed map[string]any, filePath string) []types.Route {
	rawRoutes := extractRoutesArray(parsed)
	out := make([]types.Route, 0, len(rawRoutes))
	for _, rr := range rawRoutes {
		method, _ := rr["method"].(string)
		path, _ := rr["path"].(string)
		if strings.TrimSpace(method) == "" || strings.TrimSpace(path) == "" {
			continue
		}
		route := types.Route{
			Method:      strings.ToUpper(strings.TrimSpace(method)),
			Path:        strings.TrimSpace(path),
			Params:      parseParams(rr),
			Body:        parseFields(rr, "body"),
			Response:    parseFields(rr, "response"),
			Auth:        asString(rr["auth"]),
			Description: asString(rr["description"]),
			SourceFile:  filePath,
		}
		if route.SourceFile == "" {
			route.SourceFile = filepath.Base(filePath)
		}
		out = append(out, route)
	}
	return out
}

func extractTextCandidates(parsed map[string]any) []string {
	var out []string
	keys := []string{"output_text", "text", "content", "response", "result", "message"}
	for _, k := range keys {
		if s, ok := parsed[k].(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	for _, k := range []string{"messages", "message"} {
		if arr, ok := parsed[k].([]any); ok {
			for _, item := range arr {
				if m, ok := item.(map[string]any); ok {
					if s, ok := m["content"].(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, s)
					}
					if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, s)
					}
				}
			}
		}
	}
	if arr, ok := parsed["output"].([]any); ok {
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
				if carr, ok := m["content"].([]any); ok {
					for _, c := range carr {
						if cm, ok := c.(map[string]any); ok {
							if s, ok := cm["text"].(string); ok && strings.TrimSpace(s) != "" {
								out = append(out, s)
							}
						}
					}
				}
			}
		}
	}
	return out
}

func extractRoutesFromJSONString(raw, filePath string) []types.Route {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end == -1 || end < start {
		return nil
	}
	clean := raw[start : end+1]
	var parsed map[string]any
	if err := json.Unmarshal([]byte(clean), &parsed); err != nil {
		return nil
	}
	return extractRoutesFromAny(parsed, filePath)
}

func extractRoutesArray(parsed map[string]any) []map[string]any {
	candidates := []any{parsed["routes"], parsed["data"], parsed["result"]}
	for _, c := range candidates {
		switch v := c.(type) {
		case []any:
			return toMapArray(v)
		case map[string]any:
			if arr, ok := v["routes"].([]any); ok {
				return toMapArray(arr)
			}
		}
	}
	return nil
}

func toMapArray(arr []any) []map[string]any {
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func parseParams(route map[string]any) []types.Param {
	var out []types.Param
	pathParams := inferParamsFromPath(asString(route["path"]))
	out = append(out, pathParams...)
	for _, k := range []string{"query_params", "queryParams"} {
		raw, ok := route[k]
		if !ok {
			continue
		}
		out = append(out, parseNamedParams(raw, "query")...)
	}
	for _, k := range []string{"header_params", "headers", "headerParams"} {
		raw, ok := route[k]
		if !ok {
			continue
		}
		out = append(out, parseNamedParams(raw, "header")...)
	}
	return dedupeParams(out)
}

func parseNamedParams(raw any, location string) []types.Param {
	var out []types.Param
	if v, ok := raw.([]any); ok {
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				p := types.Param{Name: asString(m["name"]), Type: fallbackString(asString(m["type"]), "string"), Required: asBool(m["required"]), In: location}
				if p.Name != "" {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

func parseFields(route map[string]any, key string) []types.Field {
	raw, ok := route[key]
	if !ok {
		return nil
	}
	out := []types.Field{}
	if v, ok := raw.([]any); ok {
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				f := types.Field{
					Name:     asString(m["name"]),
					Type:     fallbackString(asString(m["type"]), "string"),
					Required: asBool(m["required"]),
					Example:  m["example"],
				}
				if f.Name != "" {
					out = append(out, f)
				}
			}
		}
	}
	return out
}
