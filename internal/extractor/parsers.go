package extractor

import (
	"path/filepath"
	"strings"

	"apilot/internal/types"
)

type Parser interface {
	Name() string
	MatchFile(filePath string) bool
	Extract(filePath string, content []byte) []types.Route
}

func DefaultParsers() []Parser {
	return []Parser{
		&GinParser{},
		&ExpressParser{},
		&FastAPIParser{},
		&DjangoParser{},
	}
}

func matchesExt(filePath string, exts ...string) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	for _, e := range exts {
		if ext == e {
			return true
		}
	}
	return false
}
