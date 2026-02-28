package diff

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"apilot/internal/types"
)

type Engine struct {
	mu    sync.RWMutex
	state map[string]types.Route
}

func New(initial map[string]types.Route) *Engine {
	cp := map[string]types.Route{}
	for k, v := range initial {
		cp[k] = v
	}
	return &Engine{state: cp}
}

func (e *Engine) CurrentState() map[string]types.Route {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make(map[string]types.Route, len(e.state))
	for k, v := range e.state {
		out[k] = v
	}
	return out
}

func (e *Engine) Apply(filePath, gitCommit string, extracted []types.Route) types.ChangeSet {
	e.mu.Lock()
	defer e.mu.Unlock()

	now := time.Now().UTC()
	cs := types.ChangeSet{
		Timestamp: now,
		FilePath:  filePath,
		GitCommit: gitCommit,
	}

	newByKey := make(map[string]types.Route, len(extracted))
	for _, r := range extracted {
		newByKey[routeKey(r)] = r
	}

	// Handle adds + modifications for routes that appear in this extraction.
	for k, after := range newByKey {
		before, exists := e.state[k]
		if !exists {
			cs.Added = append(cs.Added, after)
			e.state[k] = after
			continue
		}

		diffs := routeDiff(before, after)
		if len(diffs) == 0 {
			continue
		}

		cs.Modified = append(cs.Modified, types.ModifiedRoute{
			Before: before,
			After:  after,
			Diff:   diffs,
		})
		e.state[k] = after
	}

	// Handle deletions for routes from this file that no longer exist.
	for k, existing := range e.state {
		if existing.SourceFile != filePath {
			continue
		}
		if _, stillExists := newByKey[k]; stillExists {
			continue
		}
		cs.Deleted = append(cs.Deleted, existing)
		delete(e.state, k)
	}

	sort.Slice(cs.Added, func(i, j int) bool { return routeKey(cs.Added[i]) < routeKey(cs.Added[j]) })
	sort.Slice(cs.Deleted, func(i, j int) bool { return routeKey(cs.Deleted[i]) < routeKey(cs.Deleted[j]) })
	sort.Slice(cs.Modified, func(i, j int) bool { return routeKey(cs.Modified[i].After) < routeKey(cs.Modified[j].After) })

	return cs
}

func routeDiff(before, after types.Route) []string {
	var out []string

	if before.Method != after.Method {
		out = append(out, fmt.Sprintf("method changed from %s to %s", before.Method, after.Method))
	}
	if before.Path != after.Path {
		out = append(out, fmt.Sprintf("path changed from %s to %s", before.Path, after.Path))
	}
	if before.Auth != after.Auth {
		out = append(out, fmt.Sprintf("auth changed from '%s' to '%s'", before.Auth, after.Auth))
	}
	if before.Description != after.Description && after.Description != "" {
		out = append(out, "description updated")
	}

	out = append(out, diffParams(before.Params, after.Params)...)
	out = append(out, diffFields("body field", before.Body, after.Body)...)
	out = append(out, diffFields("response field", before.Response, after.Response)...)

	return out
}

func diffParams(before, after []types.Param) []string {
	var out []string
	bMap := make(map[string]types.Param, len(before))
	aMap := make(map[string]types.Param, len(after))

	for _, p := range before {
		bMap[paramKey(p)] = p
	}
	for _, p := range after {
		aMap[paramKey(p)] = p
	}

	for k, a := range aMap {
		b, exists := bMap[k]
		if !exists {
			out = append(out, fmt.Sprintf("param '%s' added (%s, %s)", a.Name, a.In, requiredLabel(a.Required)))
			continue
		}
		if b.Type != a.Type {
			out = append(out, fmt.Sprintf("param '%s' type changed from %s to %s", a.Name, b.Type, a.Type))
		}
		if b.Required != a.Required {
			out = append(out, fmt.Sprintf("param '%s' requirement changed to %s", a.Name, requiredLabel(a.Required)))
		}
		if b.In != a.In {
			out = append(out, fmt.Sprintf("param '%s' moved from %s to %s", a.Name, b.In, a.In))
		}
	}
	for k, b := range bMap {
		if _, exists := aMap[k]; !exists {
			out = append(out, fmt.Sprintf("param '%s' removed (%s)", b.Name, b.In))
		}
	}

	sort.Strings(out)
	return out
}

func diffFields(label string, before, after []types.Field) []string {
	var out []string
	bMap := make(map[string]types.Field, len(before))
	aMap := make(map[string]types.Field, len(after))

	for _, f := range before {
		bMap[strings.ToLower(f.Name)] = f
	}
	for _, f := range after {
		aMap[strings.ToLower(f.Name)] = f
	}

	for k, a := range aMap {
		b, exists := bMap[k]
		if !exists {
			out = append(out, fmt.Sprintf("new %s '%s' added (%s)", label, a.Name, requiredLabel(a.Required)))
			continue
		}
		if !reflect.DeepEqual(b, a) {
			if b.Type != a.Type {
				out = append(out, fmt.Sprintf("%s '%s' type changed from %s to %s", label, a.Name, b.Type, a.Type))
			}
			if b.Required != a.Required {
				out = append(out, fmt.Sprintf("%s '%s' requirement changed to %s", label, a.Name, requiredLabel(a.Required)))
			}
		}
	}
	for k, b := range bMap {
		if _, exists := aMap[k]; !exists {
			out = append(out, fmt.Sprintf("%s '%s' removed", label, b.Name))
		}
	}

	sort.Strings(out)
	return out
}

func routeKey(r types.Route) string {
	return strings.ToUpper(strings.TrimSpace(r.Method)) + ":" + strings.TrimSpace(r.Path)
}

func paramKey(p types.Param) string {
	return strings.ToLower(strings.TrimSpace(p.Name)) + ":" + strings.ToLower(strings.TrimSpace(p.In))
}

func requiredLabel(required bool) string {
	if required {
		return "required"
	}
	return "optional"
}
