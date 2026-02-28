package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"apilot/internal/types"
)

func appendPending(cs types.ChangeSet) error {
	pending, err := loadPending()
	if err != nil {
		return err
	}
	pending = append(pending, cs)
	return savePending(pending)
}

func savePending(pending []types.ChangeSet) error {
	if err := os.MkdirAll(".apilot", 0o755); err != nil {
		return fmt.Errorf("create .apilot dir: %w", err)
	}
	b, err := json.MarshalIndent(pending, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal pending changes: %w", err)
	}
	if err := os.WriteFile(pendingPath, b, 0o644); err != nil {
		return fmt.Errorf("write pending file: %w", err)
	}
	return nil
}

func loadPending() ([]types.ChangeSet, error) {
	b, err := os.ReadFile(pendingPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read pending file: %w", err)
	}
	if len(b) == 0 {
		return nil, nil
	}
	var pending []types.ChangeSet
	if err := json.Unmarshal(b, &pending); err != nil {
		return nil, fmt.Errorf("unmarshal pending file: %w", err)
	}
	return pending, nil
}

func routeKey(r types.Route) string {
	return strings.ToUpper(strings.TrimSpace(r.Method)) + ":" + strings.TrimSpace(r.Path)
}

func hasChanges(cs types.ChangeSet) bool {
	return len(cs.Added) > 0 || len(cs.Modified) > 0 || len(cs.Deleted) > 0
}
