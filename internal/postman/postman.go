package postman

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/manifoldco/promptui"

	"apilot/internal/types"
)

const (
	baseURL    = "https://api.getpostman.com"
	maxRetries = 3
)

type Client interface {
	ListWorkspaces(ctx context.Context) ([]Workspace, error)
	CreateCollection(ctx context.Context, workspaceID, name, description string) (string, error)
	DeleteCollection(ctx context.Context, collectionID string) error
	AddRequest(ctx context.Context, collectionID string, route types.Route) (string, error)
	UpdateRequest(ctx context.Context, collectionID, requestID string, route types.Route) error
	DeleteRequest(ctx context.Context, collectionID, requestID string) error
}

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type PostmanClient struct {
	apiKey     string
	httpClient *http.Client
}

func New(apiKey string) *PostmanClient {
	return &PostmanClient{
		apiKey: strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			// Intentionally no client timeout: caller controls cancellation via context.
			Timeout: 0,
		},
	}
}

func (c *PostmanClient) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	var resp struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/workspaces", nil, &resp); err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	return resp.Workspaces, nil
}

func (c *PostmanClient) CreateCollection(ctx context.Context, workspaceID, name, description string) (string, error) {
	path := "/collections?workspace=" + workspaceID
	body := map[string]any{
		"collection": map[string]any{
			"info": map[string]any{
				"name":        name,
				"schema":      "https://schema.getpostman.com/json/collection/v2.1.0/collection.json",
				"description": description,
			},
			"item": []any{},
			"variable": []map[string]any{
				{
					"key":   "base_url",
					"value": "http://localhost:8080",
					"type":  "string",
				},
				{"key": "bearer_token", "value": "", "type": "string"},
			},
		},
	}

	var resp struct {
		Collection struct {
			UID string `json:"uid"`
		} `json:"collection"`
	}
	if err := c.doJSON(ctx, http.MethodPost, path, body, &resp); err != nil {
		return "", fmt.Errorf("create postman collection: %w", err)
	}
	if strings.TrimSpace(resp.Collection.UID) == "" {
		return "", fmt.Errorf("postman response missing collection id")
	}
	return resp.Collection.UID, nil
}

func (c *PostmanClient) DeleteCollection(ctx context.Context, collectionID string) error {
	path := fmt.Sprintf("/collections/%s", collectionID)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, nil); err != nil {
		if isCollectionNotFoundErr(err) {
			return nil
		}
		return fmt.Errorf("delete collection %s: %w", collectionID, err)
	}
	return nil
}

func (c *PostmanClient) AddRequest(ctx context.Context, collectionID string, route types.Route) (string, error) {
	collection, err := c.getCollection(ctx, collectionID)
	if err != nil {
		return "", err
	}
	key := routeStateKey(route)
	collection = removeRequestByRouteKey(collection, key)
	collection = insertRouteIntoFolders(collection, route)
	if err := c.putCollection(ctx, collectionID, collection); err != nil {
		return "", err
	}
	return key, nil
}

func (c *PostmanClient) UpdateRequest(ctx context.Context, collectionID, requestID string, route types.Route) error {
	collection, err := c.getCollection(ctx, collectionID)
	if err != nil {
		return err
	}
	key := requestID
	if strings.TrimSpace(key) == "" {
		key = routeStateKey(route)
	}
	collection = removeRequestByRouteKey(collection, key)
	collection = insertRouteIntoFolders(collection, route)
	if err := c.putCollection(ctx, collectionID, collection); err != nil {
		return err
	}
	return nil
}

func (c *PostmanClient) DeleteRequest(ctx context.Context, collectionID, requestID string) error {
	collection, err := c.getCollection(ctx, collectionID)
	if err != nil {
		return err
	}
	collection = removeRequestByRouteKey(collection, requestID)
	if err := c.putCollection(ctx, collectionID, collection); err != nil {
		return err
	}
	return nil
}

type State struct {
	ProjectName   string                    `json:"projectName"`
	WorkspaceID   string                    `json:"workspaceId"`
	WorkspaceName string                    `json:"workspaceName"`
	CollectionID  string                    `json:"collectionId"`
	CreatedAt     time.Time                 `json:"createdAt"`
	LastSyncedAt  time.Time                 `json:"lastSyncedAt"`
	Routes        map[string]RouteSyncState `json:"routes"`
}

type RouteSyncState struct {
	PostmanRequestID string    `json:"postmanRequestId"`
	LastHash         string    `json:"lastHash"`
	SyncedAt         time.Time `json:"syncedAt"`
	PendingSync      bool      `json:"pendingSync,omitempty"`
	LastError        string    `json:"lastError,omitempty"`
}

type StateStore struct {
	path string
	mu   sync.Mutex
}

func NewStateStore(path string) *StateStore {
	return &StateStore{path: path}
}

func (s *StateStore) Load() (*State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("unmarshal postman state: %w", err)
	}
	if st.Routes == nil {
		st.Routes = map[string]RouteSyncState{}
	}
	return &st, nil
}

func (s *StateStore) Save(st *State) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if st.Routes == nil {
		st.Routes = map[string]RouteSyncState{}
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal postman state: %w", err)
	}
	if err := os.WriteFile(s.path, b, 0o644); err != nil {
		return fmt.Errorf("write postman state file: %w", err)
	}
	return nil
}

func SelectWorkspace(preferredName string, workspaces []Workspace) (Workspace, error) {
	if len(workspaces) == 0 {
		return Workspace{}, fmt.Errorf("no postman workspaces found for this API key")
	}

	if strings.TrimSpace(preferredName) != "" {
		for _, ws := range workspaces {
			if strings.EqualFold(ws.Name, preferredName) {
				return ws, nil
			}
		}
		var names []string
		for _, ws := range workspaces {
			names = append(names, fmt.Sprintf("%s (%s)", ws.Name, ws.Type))
		}
		return Workspace{}, fmt.Errorf("workspace %q not found; available workspaces: %s", preferredName, strings.Join(names, ", "))
	}

	fmt.Println("🔍 Fetching your Postman workspaces...")
	fmt.Println()

	items := make([]string, 0, len(workspaces))
	for _, ws := range workspaces {
		items = append(items, fmt.Sprintf("%s (%s)", ws.Name, ws.Type))
	}

	prompt := promptui.Select{
		Label: "Select a workspace",
		Items: items,
		Size:  len(items),
		Templates: &promptui.SelectTemplates{
			Label:    "{{ . }}:",
			Active:   "▸ {{ . | cyan }}",
			Inactive: "  {{ . }}",
			Selected: "✓ {{ . | green }}",
		},
		Stdout: &bellSkipper{out: os.Stdout},
	}
	idx, _, err := prompt.Run()
	if err != nil {
		return Workspace{}, fmt.Errorf("workspace selection cancelled: %w", err)
	}
	return workspaces[idx], nil
}

func requestPayload(route types.Route) map[string]any {
	path := ensureLeadingSlash(route.Path)
	description := fmt.Sprintf("Auto-documented by apilot.\nSource: %s:%d", route.SourceFile, route.LineNumber)
	if strings.TrimSpace(route.SourceFile) == "" {
		description = "Auto-documented by apilot."
	}
	if strings.TrimSpace(route.Description) != "" {
		description = route.Description + "\n\n" + description
	}
	description = description + fmt.Sprintf("\nChangelog:\n- Last synced by apilot at %s", time.Now().UTC().Format(time.RFC3339))
	description = description + fmt.Sprintf("\nAPILOT_KEY: %s", routeStateKey(route))

	payload := map[string]any{
		"name": endpointDisplayName(route),
		"request": map[string]any{
			"method":      strings.ToUpper(route.Method),
			"header":      mapHeaders(route),
			"auth":        mapAuth(route.Auth),
			"url":         mapURL(path, route.Params),
			"description": description,
		},
		"response": []any{},
	}
	if len(route.Body) > 0 {
		payload["request"].(map[string]any)["body"] = map[string]any{
			"mode": "raw",
			"raw":  marshalBodyExample(route.Body),
			"options": map[string]any{
				"raw": map[string]any{
					"language": "json",
				},
			},
		}
	}
	if len(route.Response) > 0 {
		payload["response"] = []any{
			map[string]any{
				"name":   "Example response",
				"status": "OK",
				"code":   200,
				"body":   marshalBodyExample(route.Response),
				"header": []map[string]any{
					{
						"key":   "Content-Type",
						"value": "application/json",
					},
					{
						"key":   "X-Request-Id",
						"value": "sample-request-id",
					},
				},
			},
		}
	}
	return payload
}

func mapHeaders(route types.Route) []map[string]any {
	out := []map[string]any{
		{
			"key":      "Accept",
			"value":    "application/json",
			"disabled": false,
		},
		{
			"key":      "Authorization",
			"value":    "Bearer {{bearer_token}}",
			"disabled": true,
		},
	}
	if len(route.Body) > 0 {
		out = append(out, map[string]any{
			"key":      "Content-Type",
			"value":    "application/json",
			"disabled": false,
		})
	}
	for _, p := range route.Params {
		if strings.ToLower(strings.TrimSpace(p.In)) != "header" {
			continue
		}
		desc := fmt.Sprintf("type: %s, required: %t", p.Type, p.Required)
		out = append(out, map[string]any{
			"key":         p.Name,
			"value":       "",
			"description": desc,
			"disabled":    !p.Required,
		})
	}
	return out
}

func mapAuth(auth string) map[string]any {
	switch strings.ToLower(strings.TrimSpace(auth)) {
	case "bearer":
		return map[string]any{
			"type": "bearer",
			"bearer": []map[string]any{
				{
					"key":   "token",
					"value": "{{bearer_token}}",
					"type":  "string",
				},
			},
		}
	case "api_key", "apikey":
		return map[string]any{"type": "apikey"}
	default:
		return map[string]any{"type": "noauth"}
	}
}

func mapURL(path string, params []types.Param) map[string]any {
	pathVars := make([]map[string]any, 0)
	queryVars := make([]map[string]any, 0)
	for _, p := range params {
		desc := fmt.Sprintf("type: %s, required: %t", p.Type, p.Required)
		switch p.In {
		case "path":
			pathVars = append(pathVars, map[string]any{
				"key":         p.Name,
				"value":       "",
				"description": desc,
			})
		case "query":
			queryVars = append(queryVars, map[string]any{
				"key":         p.Name,
				"value":       "",
				"description": desc,
				"disabled":    !p.Required,
			})
		}
	}

	return map[string]any{
		"raw":      "{{base_url}}" + path,
		"host":     []string{"{{base_url}}"},
		"path":     splitPath(path),
		"variable": pathVars,
		"query":    queryVars,
	}
}

func (c *PostmanClient) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("X-Api-Key", c.apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("execute request %s %s: %w", method, path, err)
			if attempt < maxRetries {
				time.Sleep(backoffDelayWithJitter(attempt, method, path))
				continue
			}
			return lastErr
		}

		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("read postman response: %w", readErr)
		}

		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries {
			time.Sleep(backoffDelayWithJitter(attempt, method, path))
			continue
		}
		if resp.StatusCode == http.StatusBadRequest && isRateLimitedBody(raw) && attempt < maxRetries {
			time.Sleep(backoffDelayWithJitter(attempt, method, path))
			continue
		}
		if resp.StatusCode >= 500 && resp.StatusCode <= 599 && attempt < maxRetries {
			time.Sleep(backoffDelayWithJitter(attempt, method, path))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("postman status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		if out != nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
		}
		return nil
	}

	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("postman request failed after retries")
}

func RouteHash(route types.Route) (string, error) {
	b, err := json.Marshal(route)
	if err != nil {
		return "", fmt.Errorf("marshal route for hash: %w", err)
	}
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:]), nil
}

func routeDisplayName(r types.Route) string {
	return strings.ToUpper(r.Method) + " " + r.Path
}

func endpointDisplayName(r types.Route) string {
	segments := splitPath(ensureLeadingSlash(r.Path))
	words := make([]string, 0, len(segments))
	for _, s := range segments {
		if s == "" || strings.HasPrefix(s, ":") {
			continue
		}
		words = append(words, strings.Title(strings.ReplaceAll(s, "-", " ")))
	}
	subject := "Endpoint"
	if len(words) > 0 {
		subject = strings.Join(words, " ")
	}
	switch strings.ToUpper(r.Method) {
	case http.MethodGet:
		if strings.Contains(r.Path, ":") {
			return "Get " + subject
		}
		return "List " + subject
	case http.MethodPost:
		return "Create " + subject
	case http.MethodPut, http.MethodPatch:
		return "Update " + subject
	case http.MethodDelete:
		return "Delete " + subject
	default:
		return subject
	}
}

func ensureLeadingSlash(path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	return "/" + path
}

func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return []string{}
	}
	return strings.Split(path, "/")
}

func marshalBodyExample(fields []types.Field) string {
	m := map[string]any{}
	for _, f := range fields {
		m[f.Name] = sampleValueForField(f)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return string(b)
}

func sampleValueForField(f types.Field) any {
	if ex, ok := normalizedExample(f.Example); ok {
		return ex
	}
	tt := strings.ToLower(strings.TrimSpace(f.Type))
	name := strings.ToLower(strings.TrimSpace(f.Name))
	switch {
	case strings.Contains(name, "email"):
		return "john.doe@example.com"
	case strings.Contains(name, "phone"):
		return "+1-202-555-0147"
	case strings.Contains(name, "zip"), strings.Contains(name, "postal"):
		return "10001"
	case strings.Contains(name, "city"):
		return "New York"
	case strings.Contains(name, "country"):
		return "USA"
	case strings.Contains(name, "state"):
		return "NY"
	case strings.Contains(name, "address"):
		return "123 Main St"
	case tt == "string":
		return "sample_" + name
	default:
		return placeholderForType(f.Type)
	}
}

func normalizedExample(v any) (any, bool) {
	if v == nil {
		return nil, false
	}
	switch ex := v.(type) {
	case string:
		s := strings.TrimSpace(ex)
		if s == "" {
			return nil, false
		}
		return s, true
	default:
		return v, true
	}
}

func placeholderForType(t string) any {
	tt := strings.ToLower(strings.TrimSpace(t))
	switch {
	case tt == "string":
		return ""
	case strings.Contains(tt, "int"), strings.Contains(tt, "float"), tt == "number":
		return 0
	case tt == "bool", tt == "boolean":
		return false
	case strings.HasPrefix(tt, "[]"), tt == "array":
		return []any{"sample_item"}
	default:
		return "sample_value"
	}
}

type bellSkipper struct {
	out io.Writer
}

func (b *bellSkipper) Write(p []byte) (int, error) {
	clean := strings.ReplaceAll(string(p), "\a", "")
	return b.out.Write([]byte(clean))
}

func (b *bellSkipper) Close() error {
	return nil
}

func backoffDelay(attempt int) time.Duration {
	return backoffDelayWithJitter(attempt, "", "")
}

func backoffDelayWithJitter(attempt int, method, path string) time.Duration {
	base := time.Duration(1<<attempt) * 250 * time.Millisecond
	if base < 250*time.Millisecond {
		base = 250 * time.Millisecond
	}
	if base > 5*time.Second {
		base = 5 * time.Second
	}
	// Deterministic jitter per request target to avoid retry stampedes.
	jitter := deterministicJitter(method + ":" + path)
	return base + jitter
}

func deterministicJitter(seed string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	// 0-199ms jitter
	return time.Duration(h.Sum32()%200) * time.Millisecond
}

func isRateLimitedBody(raw []byte) bool {
	msg := strings.ToLower(strings.TrimSpace(string(raw)))
	return strings.Contains(msg, `"name":"ratelimited"`) ||
		strings.Contains(msg, "rate limit exceeded") ||
		strings.Contains(msg, "ratelimited")
}

func folderPathForRoute(path string) string {
	parts := splitPath(path)
	filtered := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || strings.HasPrefix(p, ":") {
			continue
		}
		filtered = append(filtered, p)
	}
	if len(filtered) <= 1 {
		return ""
	}
	return strings.Join(filtered[:len(filtered)-1], "/")
}

func extractIdentifier(v any) string {
	switch obj := v.(type) {
	case map[string]any:
		for _, key := range []string{"id", "uid", "_postman_id", "requestId"} {
			if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		for _, nestedKey := range []string{"request", "item", "data", "result"} {
			if nested, ok := obj[nestedKey]; ok {
				if id := extractIdentifier(nested); id != "" {
					return id
				}
			}
		}
		for _, nested := range obj {
			if id := extractIdentifier(nested); id != "" {
				return id
			}
		}
	case []any:
		for _, item := range obj {
			if id := extractIdentifier(item); id != "" {
				return id
			}
		}
	}
	return ""
}

func routeStateKey(r types.Route) string {
	return strings.ToUpper(strings.TrimSpace(r.Method)) + ":" + strings.TrimSpace(r.Path)
}

func (c *PostmanClient) getCollection(ctx context.Context, collectionID string) (map[string]any, error) {
	var env map[string]any
	path := fmt.Sprintf("/collections/%s", collectionID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &env); err != nil {
		return nil, fmt.Errorf("get collection: %w", err)
	}
	col, ok := env["collection"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("postman response missing collection")
	}
	if _, ok := col["item"].([]any); !ok {
		col["item"] = []any{}
	}
	return col, nil
}

func (c *PostmanClient) putCollection(ctx context.Context, collectionID string, collection map[string]any) error {
	path := fmt.Sprintf("/collections/%s", collectionID)
	body := map[string]any{"collection": collection}
	if err := c.doJSON(ctx, http.MethodPut, path, body, nil); err != nil {
		return fmt.Errorf("update collection: %w", err)
	}
	return nil
}

func insertRouteIntoFolders(collection map[string]any, route types.Route) map[string]any {
	items, _ := collection["item"].([]any)
	payload := requestPayload(route)
	folders := folderSegments(route.Path)
	items = upsertItemInFolders(items, folders, payload)
	collection["item"] = items
	return collection
}

func removeRequestByRouteKey(collection map[string]any, key string) map[string]any {
	items, _ := collection["item"].([]any)
	items, _ = removeItemByKey(items, key)
	collection["item"] = items
	return collection
}

func upsertItemInFolders(items []any, folders []string, payload map[string]any) []any {
	if len(folders) == 0 {
		return append(items, payload)
	}
	name := folders[0]
	for i, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if req := m["request"]; req != nil {
			continue
		}
		if strings.EqualFold(asString(m["name"]), name) {
			child, _ := m["item"].([]any)
			m["item"] = upsertItemInFolders(child, folders[1:], payload)
			items[i] = m
			return items
		}
	}
	newFolder := map[string]any{
		"name": name,
		"item": upsertItemInFolders([]any{}, folders[1:], payload),
	}
	return append(items, newFolder)
}

func removeItemByKey(items []any, key string) ([]any, bool) {
	removed := false
	out := make([]any, 0, len(items))
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			out = append(out, raw)
			continue
		}
		if req := m["request"]; req != nil {
			if itemRouteKey(m) == key {
				removed = true
				continue
			}
			out = append(out, m)
			continue
		}
		child, _ := m["item"].([]any)
		newChild, childRemoved := removeItemByKey(child, key)
		if childRemoved {
			removed = true
		}
		m["item"] = newChild
		out = append(out, m)
	}
	return out, removed
}

func itemRouteKey(item map[string]any) string {
	req, ok := item["request"].(map[string]any)
	if !ok {
		return ""
	}
	method := strings.ToUpper(asString(req["method"]))
	path := ""
	if urlMap, ok := req["url"].(map[string]any); ok {
		path = asString(urlMap["raw"])
		path = strings.TrimPrefix(path, "{{base_url}}")
		path = strings.TrimPrefix(path, "{{baseUrl}}")
	}
	desc := asString(req["description"])
	for _, line := range strings.Split(desc, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "APILOT_KEY:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "APILOT_KEY:"))
		}
	}
	if method == "" || path == "" {
		return ""
	}
	return method + ":" + path
}

func folderSegments(path string) []string {
	parts := splitPath(path)
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if i == len(parts)-1 {
			break
		}
		if p == "" || strings.HasPrefix(p, ":") {
			continue
		}
		out = append(out, titleCaseWords(strings.ReplaceAll(p, "-", " ")))
	}
	return out
}

func titleCaseWords(s string) string {
	parts := strings.Fields(strings.TrimSpace(strings.ToLower(s)))
	for i := range parts {
		if len(parts[i]) == 0 {
			continue
		}
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, " ")
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func isCollectionNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "postman status 404") &&
		(strings.Contains(msg, "instancenotfounderror") || strings.Contains(msg, "does not exist"))
}
