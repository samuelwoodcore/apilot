package config

import (
	"fmt"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	AIExtractorProvider   string
	PioneerAPIKey         string
	PioneerEndpoint       string
	PioneerModel          string
	PioneerTask           string
	OpenAIAPIKey          string
	OpenAIExtractModel    string
	OpenAIExtractEndpoint string
	DocMode               string
	DocAIModel            string
	PostmanAPIKey         string
	PostmanWorkspaceName  string
	Neo4jURI              string
	Neo4jUser             string
	Neo4jPassword         string
	WatchDir              string
	SupportedFrameworks   []string
	Debug                 bool
}

func Load() (*Config, error) {
	viper.SetConfigFile(".env")
	viper.SetConfigType("env")
	viper.AutomaticEnv()

	viper.SetDefault("WATCH_DIR", ".")
	viper.SetDefault("AI_EXTRACTOR_PROVIDER", "openai")
	viper.SetDefault("SUPPORTED_FRAMEWORKS", "express,fastapi,django,gin,echo")
	viper.SetDefault("PIONEER_ENDPOINT", "https://api.pioneer.ai/inference")
	viper.SetDefault("PIONEER_MODEL", "base:Qwen/Qwen3-32B")
	viper.SetDefault("PIONEER_TASK", "generate")
	viper.SetDefault("OPENAI_EXTRACT_MODEL", "gpt-4.1-mini")
	viper.SetDefault("OPENAI_EXTRACT_ENDPOINT", "https://api.openai.com/v1/responses")
	viper.SetDefault("DOC_MODE", "deep")
	viper.SetDefault("DOC_AI_MODEL", "gpt-4.1-mini")
	viper.SetDefault("DEBUG", false)

	_ = viper.ReadInConfig()

	cfg := &Config{
		AIExtractorProvider:   strings.ToLower(strings.TrimSpace(viper.GetString("AI_EXTRACTOR_PROVIDER"))),
		PioneerAPIKey:         viper.GetString("PIONEER_API_KEY"),
		PioneerEndpoint:       viper.GetString("PIONEER_ENDPOINT"),
		PioneerModel:          viper.GetString("PIONEER_MODEL"),
		PioneerTask:           viper.GetString("PIONEER_TASK"),
		OpenAIAPIKey:          viper.GetString("OPENAI_API_KEY"),
		OpenAIExtractModel:    viper.GetString("OPENAI_EXTRACT_MODEL"),
		OpenAIExtractEndpoint: viper.GetString("OPENAI_EXTRACT_ENDPOINT"),
		DocMode:               strings.ToLower(strings.TrimSpace(viper.GetString("DOC_MODE"))),
		DocAIModel:            viper.GetString("DOC_AI_MODEL"),
		PostmanAPIKey:         viper.GetString("POSTMAN_API_KEY"),
		PostmanWorkspaceName:  viper.GetString("POSTMAN_WORKSPACE_NAME"),
		Neo4jURI:              viper.GetString("NEO4J_URI"),
		Neo4jUser:             viper.GetString("NEO4J_USER"),
		Neo4jPassword:         viper.GetString("NEO4J_PASSWORD"),
		WatchDir:              viper.GetString("WATCH_DIR"),
		SupportedFrameworks:   splitAndTrim(viper.GetString("SUPPORTED_FRAMEWORKS")),
		Debug:                 viper.GetBool("DEBUG"),
	}

	if cfg.WatchDir == "" {
		return nil, fmt.Errorf("WATCH_DIR cannot be empty")
	}
	if cfg.AIExtractorProvider == "" {
		cfg.AIExtractorProvider = "openai"
	}
	if cfg.DocMode == "" {
		cfg.DocMode = "deep"
	}
	if strings.TrimSpace(cfg.DocAIModel) == "" {
		cfg.DocAIModel = "gpt-4.1-mini"
	}

	return cfg, nil
}

func splitAndTrim(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
