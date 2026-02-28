package extractor

import (
	"bytes"
	"regexp"
	"strings"

	"apilot/internal/types"
)

var (
	djangoPathPattern    = regexp.MustCompile(`(?mi)\bpath\s*\(\s*["']([^"']+)["']`)
	djangoRePathPattern  = regexp.MustCompile(`(?mi)\bre_path\s*\(\s*r?["']([^"']+)["']`)
	djangoMethodPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?mi)\bdef\s+(get)\s*\(`),
		regexp.MustCompile(`(?mi)\bdef\s+(post)\s*\(`),
		regexp.MustCompile(`(?mi)\bdef\s+(put)\s*\(`),
		regexp.MustCompile(`(?mi)\bdef\s+(patch)\s*\(`),
		regexp.MustCompile(`(?mi)\bdef\s+(delete)\s*\(`),
	}
)

type DjangoParser struct{}

func (p *DjangoParser) Name() string { return "django" }

func (p *DjangoParser) MatchFile(filePath string) bool {
	return matchesExt(filePath, ".py")
}

func (p *DjangoParser) Extract(filePath string, content []byte) []types.Route {
	matches := [][]int{}
	matches = append(matches, djangoPathPattern.FindAllSubmatchIndex(content, -1)...)
	matches = append(matches, djangoRePathPattern.FindAllSubmatchIndex(content, -1)...)
	if len(matches) == 0 {
		return nil
	}

	methods := detectDjangoMethods(content)
	if len(methods) == 0 {
		methods = []string{"GET"}
	}

	routes := make([]types.Route, 0, len(matches))
	for _, m := range matches {
		if len(m) < 4 {
			continue
		}
		raw := string(content[m[2]:m[3]])
		path := normalizeDjangoPath(raw)
		lineNumber := 1 + bytes.Count(content[:m[0]], []byte("\n"))
		for _, method := range methods {
			routes = append(routes, types.Route{
				Method:      strings.ToUpper(method),
				Path:        path,
				Params:      inferParamsFromPath(path),
				SourceFile:  filePath,
				LineNumber:  lineNumber,
				Description: "Django route detected by apilot",
			})
		}
	}
	return dedupe(routes)
}

func normalizeDjangoPath(path string) string {
	path = strings.TrimSpace(path)
	path = strings.TrimPrefix(path, "^")
	path = strings.TrimSuffix(path, "$")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if strings.HasSuffix(path, "/") && path != "/" {
		path = strings.TrimSuffix(path, "/")
	}

	re := regexp.MustCompile(`<[^:>]+:([^>]+)>`)
	path = re.ReplaceAllString(path, ":$1")
	path = strings.ReplaceAll(path, "<str:", ":")
	path = strings.ReplaceAll(path, "<int:", ":")
	path = strings.ReplaceAll(path, "<uuid:", ":")
	path = strings.ReplaceAll(path, ">", "")
	path = strings.ReplaceAll(path, "<", "")
	return path
}

func detectDjangoMethods(content []byte) []string {
	methodSet := map[string]struct{}{}
	for _, p := range djangoMethodPatterns {
		matches := p.FindAllSubmatch(content, -1)
		for _, m := range matches {
			if len(m) > 1 {
				methodSet[strings.ToUpper(string(m[1]))] = struct{}{}
			}
		}
	}
	if len(methodSet) == 0 {
		return nil
	}
	methods := make([]string, 0, len(methodSet))
	for m := range methodSet {
		methods = append(methods, m)
	}
	return methods
}
