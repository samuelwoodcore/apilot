package extractor

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"apilot/internal/types"
)

var (
	ginRoutePattern = regexp.MustCompile(`(?m)(\w+)\.(GET|POST|PUT|PATCH|DELETE|OPTIONS|HEAD)\s*\(\s*"([^"]*)"`)
	ginGroupPattern = regexp.MustCompile(`(?m)(\w+)\s*:=\s*(\w+)\.Group\(\s*"([^"]+)"\s*\)`)
	ginBindPattern  = regexp.MustCompile(`\.\s*ShouldBindJSON\s*\(\s*&(\w+)\s*\)`)
	ginHeadPattern  = regexp.MustCompile(`\.\s*ShouldBindHeader\s*\(\s*&(\w+)\s*\)`)
	ginRespPattern  = regexp.MustCompile(`\.\s*JSON\s*\([^,]+,\s*([A-Za-z_]\w*)\s*\{`)
	ginMapRespPat   = regexp.MustCompile(`\.\s*JSON\s*\([^,]+,\s*gin\.H\s*\{([^}]*)\}`)
	goStructPattern = regexp.MustCompile(`(?s)type\s+([A-Za-z_]\w*)\s+struct\s*\{(.*?)\}`)
	goFieldPattern  = regexp.MustCompile("(?m)^\\s*([A-Za-z_][A-Za-z0-9_]*)\\s+([^`\\n]+?)(?:\\s+`([^`]*)`)?\\s*$")
	jsonTagPattern  = regexp.MustCompile(`json:"([^",]+)(?:,[^"]*)?"`)
	headTagPattern  = regexp.MustCompile(`header:"([^",]+)(?:,[^"]*)?"`)
	bindTagPattern  = regexp.MustCompile(`binding:"([^"]+)"`)
)

type parsedStructField struct {
	Name       string
	Type       string
	JSONName   string
	HeaderName string
	Required   bool
}

type GinParser struct{}

func (p *GinParser) Name() string { return "gin" }

func (p *GinParser) MatchFile(filePath string) bool {
	return matchesExt(filePath, ".go")
}

func (p *GinParser) Extract(filePath string, content []byte) []types.Route {
	structs := parseStructs(string(content))
	prefixes := ginGroupPrefixes(content)
	matches := ginRoutePattern.FindAllSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return nil
	}
	routes := make([]types.Route, 0, len(matches))
	for _, m := range matches {
		if len(m) < 8 {
			continue
		}
		receiver := strings.TrimSpace(string(content[m[2]:m[3]]))
		method := strings.ToUpper(string(content[m[4]:m[5]]))
		rawPath := string(content[m[6]:m[7]])
		path := joinRoutePath(prefixes[receiver], rawPath)
		handler := extractInlineHandler(content, m[0])

		params := inferParamsFromPath(path)
		params = append(params, inferHeaderParams(handler, structs)...)
		body := inferBoundFields(handler, structs, ginBindPattern, "json")
		response := inferResponseFields(handler, structs)
		routes = append(routes, types.Route{
			Method:     method,
			Path:       path,
			Params:     dedupeParams(params),
			Body:       body,
			Response:   response,
			SourceFile: filePath,
			LineNumber: 1 + bytes.Count(content[:m[0]], []byte("\n")),
		})
	}
	return dedupe(routes)
}

func ginGroupPrefixes(content []byte) map[string]string {
	out := map[string]string{
		"r":      "",
		"router": "",
		"engine": "",
		"g":      "",
	}
	matches := ginGroupPattern.FindAllSubmatch(content, -1)
	for i := 0; i < len(matches)*2; i++ {
		changed := false
		for _, m := range matches {
			if len(m) < 4 {
				continue
			}
			child := strings.TrimSpace(string(m[1]))
			parent := strings.TrimSpace(string(m[2]))
			groupPath := strings.TrimSpace(string(m[3]))
			parentPrefix, ok := out[parent]
			if !ok {
				// Unknown parent (often function arg). Treat as root and keep resolving children.
				parentPrefix = ""
			}
			joined := joinRoutePath(parentPrefix, groupPath)
			if out[child] != joined {
				out[child] = joined
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return out
}

func joinRoutePath(prefix, suffix string) string {
	prefix = strings.TrimSpace(prefix)
	suffix = strings.TrimSpace(suffix)
	switch {
	case prefix == "" && suffix == "":
		return "/"
	case prefix == "":
		return ensureSlash(suffix)
	case suffix == "":
		return ensureSlash(prefix)
	default:
		return ensureSlash(strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(suffix, "/"))
	}
}

func ensureSlash(s string) string {
	if strings.HasPrefix(s, "/") {
		return s
	}
	return "/" + s
}

func extractInlineHandler(content []byte, routeStart int) string {
	if routeStart < 0 || routeStart >= len(content) {
		return ""
	}
	rest := content[routeStart:]
	funcIdx := bytes.Index(rest, []byte("func("))
	if funcIdx < 0 {
		funcIdx = bytes.Index(rest, []byte("func ("))
		if funcIdx < 0 {
			return ""
		}
	}
	fromFunc := rest[funcIdx:]
	openIdx := bytes.IndexByte(fromFunc, '{')
	if openIdx < 0 {
		return ""
	}
	depth := 0
	for i := openIdx; i < len(fromFunc); i++ {
		switch fromFunc[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return string(fromFunc[openIdx+1 : i])
			}
		}
	}
	return ""
}

func parseStructs(content string) map[string][]parsedStructField {
	out := make(map[string][]parsedStructField)
	matches := goStructPattern.FindAllStringSubmatch(content, -1)
	for _, m := range matches {
		if len(m) < 3 {
			continue
		}
		name := strings.TrimSpace(m[1])
		body := m[2]
		fields := make([]parsedStructField, 0)
		fieldMatches := goFieldPattern.FindAllStringSubmatch(body, -1)
		for _, fm := range fieldMatches {
			if len(fm) < 3 {
				continue
			}
			tag := ""
			if len(fm) >= 4 {
				tag = fm[3]
			}
			field := parsedStructField{
				Name:       strings.TrimSpace(fm[1]),
				Type:       normalizeGoType(strings.TrimSpace(fm[2])),
				JSONName:   parseTagValue(tag, jsonTagPattern),
				HeaderName: parseTagValue(tag, headTagPattern),
				Required:   strings.Contains(strings.ToLower(parseTagValue(tag, bindTagPattern)), "required"),
			}
			fields = append(fields, field)
		}
		out[name] = fields
	}
	return out
}

func inferBoundFields(handler string, structs map[string][]parsedStructField, bindPattern *regexp.Regexp, mode string) []types.Field {
	out := make([]types.Field, 0)
	if strings.TrimSpace(handler) == "" {
		return out
	}
	varRegex := regexp.MustCompile(`(?m)\bvar\s+([A-Za-z_]\w*)\s+([A-Za-z_]\w*)`)
	varByName := map[string]string{}
	for _, m := range varRegex.FindAllStringSubmatch(handler, -1) {
		if len(m) < 3 {
			continue
		}
		varByName[m[1]] = m[2]
	}

	for _, m := range bindPattern.FindAllStringSubmatch(handler, -1) {
		if len(m) < 2 {
			continue
		}
		vn := m[1]
		structName := varByName[vn]
		for _, sf := range structs[structName] {
			name := sf.Name
			switch mode {
			case "json":
				if sf.JSONName == "" || sf.JSONName == "-" {
					continue
				}
				name = sf.JSONName
			case "header":
				if sf.HeaderName == "" || sf.HeaderName == "-" {
					continue
				}
				name = sf.HeaderName
			}
			out = append(out, types.Field{
				Name:     name,
				Type:     sf.Type,
				Required: sf.Required,
			})
		}
	}
	return dedupeFields(out)
}

func inferHeaderParams(handler string, structs map[string][]parsedStructField) []types.Param {
	out := make([]types.Param, 0)
	fields := inferBoundFields(handler, structs, ginHeadPattern, "header")
	for _, f := range fields {
		out = append(out, types.Param{
			Name:     f.Name,
			Type:     f.Type,
			Required: f.Required,
			In:       "header",
		})
	}
	return out
}

func inferResponseFields(handler string, structs map[string][]parsedStructField) []types.Field {
	out := make([]types.Field, 0)
	if strings.TrimSpace(handler) == "" {
		return out
	}
	for _, m := range ginRespPattern.FindAllStringSubmatch(handler, -1) {
		if len(m) < 2 {
			continue
		}
		for _, sf := range structs[m[1]] {
			if sf.JSONName == "" || sf.JSONName == "-" {
				continue
			}
			out = append(out, types.Field{Name: sf.JSONName, Type: sf.Type, Required: sf.Required})
		}
	}
	for _, m := range ginMapRespPat.FindAllStringSubmatch(handler, -1) {
		if len(m) < 2 {
			continue
		}
		keys := parseMapKeys(m[1])
		for _, k := range keys {
			out = append(out, types.Field{Name: k, Type: "string"})
		}
	}
	return dedupeFields(out)
}

func parseMapKeys(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		kv := strings.SplitN(p, ":", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.Trim(strings.TrimSpace(kv[0]), `"`)
		if key != "" {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

func parseTagValue(tag string, pattern *regexp.Regexp) string {
	if strings.TrimSpace(tag) == "" {
		return ""
	}
	m := pattern.FindStringSubmatch(tag)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func normalizeGoType(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "*")
	switch {
	case strings.HasPrefix(t, "[]"):
		return "array"
	case t == "string":
		return "string"
	case strings.HasPrefix(t, "int"), strings.HasPrefix(t, "uint"), strings.HasPrefix(t, "float"):
		return "number"
	case t == "bool":
		return "boolean"
	default:
		return strings.ToLower(t)
	}
}

func dedupeFields(in []types.Field) []types.Field {
	seen := make(map[string]types.Field, len(in))
	for _, f := range in {
		key := strings.ToLower(strings.TrimSpace(f.Name))
		if key == "" {
			continue
		}
		seen[key] = f
	}
	out := make([]types.Field, 0, len(seen))
	for _, f := range seen {
		out = append(out, f)
	}
	return out
}
