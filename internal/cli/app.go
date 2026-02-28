package cli

import (
	"context"
	"fmt"
	"os"

	"apilot/config"
	"apilot/internal/notifier"
)

const (
	postmanStatePath = ".apilot/state.json"
	routeStatePath   = ".apilot/routes_state.json"
	pendingPath      = ".apilot/pending.json"
)

type App struct {
	ctx      context.Context
	notifier *notifier.Notifier
	cfg      *config.Config
	project  string
}

func NewApp(ctx context.Context) *App {
	return &App{
		ctx:      ctx,
		notifier: notifier.New(os.Stdout),
	}
}

func (a *App) debugf(format string, args ...any) {
	if a == nil || a.cfg == nil || !a.cfg.Debug {
		return
	}
	fmt.Printf("[DEBUG] "+format+"\n", args...)
}
