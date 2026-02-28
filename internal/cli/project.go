package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"apilot/config"
	"apilot/internal/extractor"
	"apilot/internal/graph"
	"apilot/internal/types"
)

func scanRoutes(ctx context.Context, cfg *config.Config) ([]string, []types.Route, map[string]types.Route, error) {
	ext := newConfiguredExtractor(cfg)
	files, err := collectSourceFiles(cfg.WatchDir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("collect source files: %w", err)
	}
	projectName := deriveProjectName(cfg.WatchDir)
	fmt.Printf("%s - scanning %d source files...\n", projectName, len(files))

	allRoutes := []types.Route{}
	state := map[string]types.Route{}
	for i, f := range files {
		content, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read %s: %w", f, err)
		}
		routes, err := ext.ExtractRoutes(ctx, f, content)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("extract routes from %s: %w", f, err)
		}
		for _, r := range routes {
			state[routeKey(r)] = r
			allRoutes = append(allRoutes, r)
		}
		if shouldLogProgress(i+1, len(files)) {
			fmt.Printf("%s - scan progress %d/%d\n", projectName, i+1, len(files))
		}
	}

	// AI-native fallback for non-standard codebase structures.
	if len(allRoutes) == 0 && strings.TrimSpace(extractorAPIKey(cfg)) != "" {
		aiRoutes, err := extractProjectWithAI(ctx, ext, files)
		if err == nil {
			for _, r := range aiRoutes {
				state[routeKey(r)] = r
				allRoutes = append(allRoutes, r)
			}
		}
	}
	stats := ext.Stats()
	if cfg.Debug && strings.TrimSpace(extractorAPIKey(cfg)) != "" {
		fmt.Printf("%s - ai extractor attempts=%d success=%d failures=%d\n", deriveProjectName(cfg.WatchDir), stats.Attempts, stats.Successes, stats.Failures)
		if stats.LastError != "" {
			fmt.Printf("%s - ai extractor last error: %s\n", deriveProjectName(cfg.WatchDir), stats.LastError)
		}
	}
	return files, allRoutes, state, nil
}

func newConfiguredExtractor(cfg *config.Config) *extractor.Extractor {
	provider := strings.ToLower(strings.TrimSpace(cfg.AIExtractorProvider))
	ext := extractor.New(extractorAPIKey(cfg))
	ext.SetProvider(provider)
	switch provider {
	case "pioneer":
		ext.SetEndpoint(cfg.PioneerEndpoint)
		ext.SetModel(cfg.PioneerModel)
		ext.SetTask(cfg.PioneerTask)
	default:
		ext.SetEndpoint(cfg.OpenAIExtractEndpoint)
		ext.SetModel(cfg.OpenAIExtractModel)
		ext.SetTask("generate")
	}
	ext.SetDebug(cfg.Debug)
	ext.SetDebugLogger(func(format string, args ...any) {
		fmt.Printf("[DEBUG][AI] "+format+"\n", args...)
	})
	ext.SetDocMode(cfg.DocMode)
	ext.SetDocModel(cfg.DocAIModel)
	ext.SetDocAPIKey(cfg.OpenAIAPIKey)
	return ext
}

func extractorAPIKey(cfg *config.Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.AIExtractorProvider)) {
	case "pioneer":
		return cfg.PioneerAPIKey
	default:
		return cfg.OpenAIAPIKey
	}
}

func extractProjectWithAI(ctx context.Context, ext *extractor.Extractor, files []string) ([]types.Route, error) {
	const maxFiles = 30
	routes := []types.Route{}
	for i, file := range files {
		if i >= maxFiles {
			break
		}
		b, err := os.ReadFile(file)
		if err != nil || len(b) == 0 {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		rs, err := ext.ExtractRoutes(callCtx, file, b)
		cancel()
		if err != nil {
			continue
		}
		routes = append(routes, rs...)
	}
	return routes, nil
}

func collectSourceFiles(root string) ([]string, error) {
	files := []string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			base := filepath.Base(path)
			if strings.HasPrefix(base, ".") && base != "." && path != root {
				return filepath.SkipDir
			}
			if base == "vendor" || base == "node_modules" || base == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".go", ".js", ".ts", ".py":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func detectFramework(projectRoot string) (string, error) {
	type detector struct {
		file     string
		matchers map[string]string
	}
	detectors := []detector{
		{
			file: filepath.Join(projectRoot, "go.mod"),
			matchers: map[string]string{
				"github.com/gin-gonic/gin": "gin",
				"github.com/labstack/echo": "echo",
				"github.com/go-chi/chi":    "chi",
				"github.com/gofiber/fiber": "fiber",
			},
		},
		{
			file: filepath.Join(projectRoot, "package.json"),
			matchers: map[string]string{
				"express": "express",
			},
		},
		{
			file: filepath.Join(projectRoot, "requirements.txt"),
			matchers: map[string]string{
				"django":  "django",
				"fastapi": "fastapi",
			},
		},
		{
			file: filepath.Join(projectRoot, "pyproject.toml"),
			matchers: map[string]string{
				"django":  "django",
				"fastapi": "fastapi",
			},
		},
	}

	for _, d := range detectors {
		b, err := os.ReadFile(d.file)
		if err != nil {
			continue
		}
		content := strings.ToLower(string(b))
		for needle, framework := range d.matchers {
			if strings.Contains(content, needle) {
				return framework, nil
			}
		}
	}
	return "unknown", nil
}

func openGraph(ctx context.Context, cfg *config.Config) (*graph.Client, func(), error) {
	if cfg.Neo4jURI == "" || cfg.Neo4jUser == "" || cfg.Neo4jPassword == "" {
		return nil, func() {}, nil
	}
	gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	client, err := graph.New(gctx, cfg.Neo4jURI, cfg.Neo4jUser, cfg.Neo4jPassword)
	if err != nil {
		return nil, nil, fmt.Errorf("connect neo4j: %w", err)
	}
	closeFn := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.Close(closeCtx)
	}
	return client, closeFn, nil
}

func bestEffortGitCommit() string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return "apilot"
	}
	return wd
}

func machineName() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "unknown-host"
	}
	return host
}

func shouldLogProgress(current, total int) bool {
	if total <= 0 {
		return false
	}
	if current == total {
		return true
	}
	// Keep progress visible but minimal.
	if current == 1 {
		return true
	}
	step := total / 5
	if step < 1 {
		step = 1
	}
	return current%step == 0
}

func deriveProjectName(watchDir string) string {
	wd := mustGetwd()
	target := watchDir
	if strings.TrimSpace(target) == "" {
		target = "."
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(wd, target)
	}
	target = filepath.Clean(target)
	base := filepath.Base(target)
	if base == "." || base == string(filepath.Separator) || strings.TrimSpace(base) == "" {
		return filepath.Base(wd)
	}
	return base
}

func normalizeCollectionName(name string) string {
	name = strings.ReplaceAll(name, "-", " ")
	name = strings.ReplaceAll(name, "_", " ")
	name = strings.ReplaceAll(name, "/", " ")

	var out []rune
	lastSpace := true
	for _, r := range name {
		isAlphaNum := (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if r >= 'a' && r <= 'z' {
			isAlphaNum = true
		}
		if isAlphaNum {
			out = append(out, r)
			lastSpace = false
			continue
		}
		if !lastSpace {
			out = append(out, ' ')
			lastSpace = true
		}
	}
	normalized := strings.TrimSpace(string(out))
	if normalized == "" {
		return "Apilot"
	}
	return toTitleWords(normalized)
}

func toTitleWords(s string) string {
	parts := strings.Fields(strings.TrimSpace(strings.ToLower(s)))
	for i := range parts {
		if len(parts[i]) == 0 {
			continue
		}
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, " ")
}
