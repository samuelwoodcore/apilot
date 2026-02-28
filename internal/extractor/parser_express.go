package extractor

import (
	"bytes"
	"regexp"
	"strings"

	"apilot/internal/types"
)

var expressRoutePattern = regexp.MustCompile(`(?mi)\b(?:app|router)\.(get|post|put|patch|delete|options|head)\s*\(\s*["']([^"']+)["']`)

type ExpressParser struct{}

func (p *ExpressParser) Name() string { return "express" }

func (p *ExpressParser) MatchFile(filePath string) bool {
	return matchesExt(filePath, ".js", ".ts")
}

func (p *ExpressParser) Extract(filePath string, content []byte) []types.Route {
	matches := expressRoutePattern.FindAllSubmatchIndex(content, -1)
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
			Description: "Express route detected by apilot",
		})
	}
	return dedupe(routes)
}
