package extractor

import (
	"strings"

	"apilot/internal/types"
)

func mergeRoutes(local, enriched []types.Route) []types.Route {
	index := map[string]types.Route{}
	for _, r := range local {
		index[routeKey(r)] = r
	}
	for _, r := range enriched {
		k := routeKey(r)
		if existing, ok := index[k]; ok {
			r.SourceFile = fallbackString(r.SourceFile, existing.SourceFile)
			if r.LineNumber == 0 {
				r.LineNumber = existing.LineNumber
			}
		}
		index[k] = r
	}

	out := make([]types.Route, 0, len(index))
	for _, r := range index {
		out = append(out, r)
	}
	return dedupe(out)
}

func inferParamsFromPath(path string) []types.Param {
	parts := strings.Split(path, "/")
	params := make([]types.Param, 0, len(parts))
	for _, p := range parts {
		if strings.HasPrefix(p, ":") && len(p) > 1 {
			params = append(params, types.Param{Name: strings.TrimPrefix(p, ":"), Type: "string", Required: true, In: "path"})
		}
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(p, "{"), "}")
			if name != "" {
				params = append(params, types.Param{Name: name, Type: "string", Required: true, In: "path"})
			}
		}
	}
	return params
}

func dedupe(routes []types.Route) []types.Route {
	seen := make(map[string]struct{}, len(routes))
	out := make([]types.Route, 0, len(routes))
	for _, r := range routes {
		k := routeKey(r)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, r)
	}
	return out
}

func dedupeParams(in []types.Param) []types.Param {
	seen := map[string]struct{}{}
	out := make([]types.Param, 0, len(in))
	for _, p := range in {
		k := p.In + ":" + p.Name
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, p)
	}
	return out
}

func routeKey(r types.Route) string {
	return strings.ToUpper(strings.TrimSpace(r.Method)) + ":" + strings.TrimSpace(r.Path)
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func fallbackString(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
