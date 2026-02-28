package extractor

import (
	"bytes"
	"regexp"
	"strings"

	"apilot/internal/types"
)

var fastAPIRoutePattern = regexp.MustCompile(`(?mi)@(?:\w+\.)?(get|post|put|patch|delete|options|head)\s*\(\s*["']([^"']+)["']`)

type FastAPIParser struct{}

func (p *FastAPIParser) Name() string { return "fastapi" }

func (p *FastAPIParser) MatchFile(filePath string) bool {
	return matchesExt(filePath, ".py")
}

func (p *FastAPIParser) Extract(filePath string, content []byte) []types.Route {
	matches := fastAPIRoutePattern.FindAllSubmatchIndex(content, -1)
	routes := make([]types.Route, 0, len(matches))
	for _, m := range matches {
		if len(m) < 6 {
			continue
		}
		method := strings.ToUpper(string(content[m[2]:m[3]]))
		path := string(content[m[4]:m[5]])
		routes = append(routes, types.Route{
			Method:      method,
			Path:        path,
			Params:      inferParamsFromPath(path),
			SourceFile:  filePath,
			LineNumber:  1 + bytes.Count(content[:m[0]], []byte("\n")),
			Description: "FastAPI route detected by apilot",
		})
	}
	return dedupe(routes)
}
