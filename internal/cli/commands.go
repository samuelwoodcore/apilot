package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/manifoldco/promptui"
	"github.com/spf13/cobra"

	"apilot/internal/classifier"
	"apilot/internal/diff"
	"apilot/internal/postman"
	"apilot/internal/types"
	"apilot/internal/watcher"
)

func (a *App) newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Scan and bootstrap Postman + graph state",
		RunE: func(_ *cobra.Command, _ []string) error {
			printInitBanner()

			if a.cfg == nil {
				return fmt.Errorf("config not loaded")
			}
			if strings.TrimSpace(a.cfg.PostmanAPIKey) == "" {
				return fmt.Errorf("POSTMAN_API_KEY is required")
			}
			projectName := deriveProjectName(a.cfg.WatchDir)
			a.project = projectName
			a.notifier.SetPrefix(projectName)
			pClient := postman.New(a.cfg.PostmanAPIKey)

			var (
				framework      string
				files          []string
				routes         []types.Route
				routeMap       map[string]types.Route
				selected       postman.Workspace
				collectionID   string
				collectionName string
				st             *postman.State
				addedCount     int
			)

			if err := runProgressStage(projectName, 1, 5, "Preparing environment", func() error {
				framework, _ = detectFramework(a.cfg.WatchDir)
				return a.handleReinitIfNeeded(pClient, projectName)
			}); err != nil {
				return err
			}
			fmt.Printf("%s - framework: %s\n", projectName, framework)
			fmt.Printf("%s - ai extractor provider: %s (configured: %t)\n", projectName, strings.ToLower(strings.TrimSpace(a.cfg.AIExtractorProvider)), strings.TrimSpace(extractorAPIKey(a.cfg)) != "")

			if err := runProgressStage(projectName, 2, 5, "Scanning routes", func() error {
				var err error
				files, routes, routeMap, err = scanRoutes(a.ctx, a.cfg)
				return err
			}); err != nil {
				return err
			}

			if err := runProgressStage(projectName, 3, 5, "Selecting workspace and creating collection", func() error {
				wsCtx, wsCancel := context.WithTimeout(a.ctx, 10*time.Second)
				workspaces, err := pClient.ListWorkspaces(wsCtx)
				wsCancel()
				if err != nil {
					return fmt.Errorf("fetch workspaces: %w", err)
				}
				selected, err = postman.SelectWorkspace(a.cfg.PostmanWorkspaceName, workspaces)
				if err != nil {
					return err
				}

				now := time.Now().UTC()
				collectionName = normalizeCollectionName(projectName)
				desc := fmt.Sprintf("Auto-generated and maintained by apilot. Do not edit manually.\nLast synced: %s", now.Format(time.RFC3339))
				createCtx, createCancel := context.WithTimeout(a.ctx, 10*time.Second)
				collectionID, err = pClient.CreateCollection(createCtx, selected.ID, collectionName, desc)
				createCancel()
				if err != nil {
					return err
				}
				st = &postman.State{
					ProjectName:   projectName,
					WorkspaceID:   selected.ID,
					WorkspaceName: selected.Name,
					CollectionID:  collectionID,
					CreatedAt:     now,
					LastSyncedAt:  now,
					Routes:        map[string]postman.RouteSyncState{},
				}
				return nil
			}); err != nil {
				return err
			}

			if err := runProgressStage(projectName, 4, 5, "Syncing endpoints to Postman", func() error {
				addedCount = 0
				for _, route := range routes {
					if err := syncRouteUpsert(a.ctx, pClient, st, route); err != nil {
						fmt.Printf("\n%s - postman sync error for %s %s: %v\n", projectName, route.Method, route.Path, err)
						continue
					}
					addedCount++
				}
				st.LastSyncedAt = time.Now().UTC()
				return nil
			}); err != nil {
				return err
			}

			if err := runProgressStage(projectName, 5, 5, "Saving local state", func() error {
				postmanStateStore := postman.NewStateStore(postmanStatePath)
				if err := postmanStateStore.Save(st); err != nil {
					return fmt.Errorf("save postman state: %w", err)
				}
				routeStateStore := watcher.NewFileStateStore(routeStatePath)
				if err := routeStateStore.Save(a.ctx, routeMap); err != nil {
					return fmt.Errorf("persist route state: %w", err)
				}
				if err := savePending(nil); err != nil {
					return fmt.Errorf("clear pending file: %w", err)
				}
				return nil
			}); err != nil {
				return err
			}

			fmt.Printf("%s - ✓ Connected to workspace %q\n", projectName, selected.Name)
			fmt.Printf("%s - ✓ Collection %q created in Postman\n", projectName, collectionName)
			fmt.Printf("%s - ✓ Scanned %d files, found %d routes\n", projectName, len(files), len(routes))
			fmt.Printf("%s - ✓ Postman collection bootstrapped with %d requests\n", projectName, addedCount)
			fmt.Printf("%s - ✓ State saved to %s\n\n", projectName, postmanStatePath)
			fmt.Printf("Collection URL: https://go.postman.co/workspace/%s/collection/%s\n\n", selected.ID, collectionID)
			fmt.Println("Run `apilot watch` to start real-time sync")
			return nil
		},
	}
}

func (a *App) handleReinitIfNeeded(pClient postman.Client, projectName string) error {
	store := postman.NewStateStore(postmanStatePath)
	existing, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load existing state: %w", err)
	}
	if existing == nil || strings.TrimSpace(existing.CollectionID) == "" {
		return nil
	}

	prompt := promptui.Select{
		Label: "Existing state found. Re-init will delete old local state and previous Postman collection. Continue?",
		Items: []string{"No", "Yes"},
		Size:  2,
		Templates: &promptui.SelectTemplates{
			Label:    "{{ . }}",
			Active:   "▸ {{ . | cyan }}",
			Inactive: "  {{ . }}",
			Selected: "✓ {{ . | green }}",
		},
	}
	idx, _, err := prompt.Run()
	if err != nil {
		return fmt.Errorf("re-init confirmation cancelled: %w", err)
	}
	if idx == 0 {
		return fmt.Errorf("init cancelled by user")
	}

	fmt.Printf("%s - removing previous Postman collection and local state...\n", projectName)
	delCtx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	if err := pClient.DeleteCollection(delCtx, existing.CollectionID); err != nil {
		return fmt.Errorf("delete previous postman collection: %w", err)
	}

	for _, p := range []string{postmanStatePath, routeStatePath, pendingPath} {
		if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", p, rmErr)
		}
	}
	fmt.Printf("%s - previous state cleanup complete\n", projectName)
	return nil
}

func (a *App) newWatchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "watch",
		Short: "Watch codebase and sync API docs in real time",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.cfg == nil {
				return fmt.Errorf("config not loaded")
			}
			projectName := deriveProjectName(a.cfg.WatchDir)
			a.project = projectName
			a.notifier.SetPrefix(projectName)
			fmt.Printf("%s - ai extractor provider: %s (configured: %t)\n", projectName, strings.ToLower(strings.TrimSpace(a.cfg.AIExtractorProvider)), strings.TrimSpace(extractorAPIKey(a.cfg)) != "")

			var (
				routeStore             = watcher.NewFileStateStore(routeStatePath)
				routeState             map[string]types.Route
				differ                 *diff.Engine
				postmanStore           = postman.NewStateStore(postmanStatePath)
				postmanState           *postman.State
				ext                    = newConfiguredExtractor(a.cfg)
				cl                     = classifier.New(a.cfg.OpenAIAPIKey)
				pClient                = postman.New(a.cfg.PostmanAPIKey)
				lastPioneerAttemptCount int
				gClient                interface {
					SaveChangeSet(context.Context, types.ChangeSet) error
				}
				gClose        func()
				currentRouteMap map[string]types.Route
			)

			if err := runProgressStage(projectName, 1, 3, "Loading watch state and services", func() error {
				var err error
				routeState, err = routeStore.Load(a.ctx)
				if err != nil {
					return fmt.Errorf("load route state: %w", err)
				}
				differ = diff.New(routeState)
				postmanState, err = postmanStore.Load()
				if err != nil {
					return fmt.Errorf("load %s: %w (run `apilot init` first)", postmanStatePath, err)
				}
				client, closeFn, err := openGraph(a.ctx, a.cfg)
				if err != nil {
					return err
				}
				gClient = client
				gClose = closeFn
				return nil
			}); err != nil {
				return err
			}
			fmt.Printf("%s - neo4j configured: %t\n", projectName, gClient != nil)
			if gClose != nil {
				defer gClose()
			}

			if err := runProgressStage(projectName, 2, 3, "Reconciling offline changes", func() error {
				var err error
				_, _, currentRouteMap, err = scanRoutes(a.ctx, a.cfg)
				if err != nil {
					return fmt.Errorf("startup rescan failed: %w", err)
				}
				return nil
			}); err != nil {
				return err
			}

			startupCS := buildStartupChangeSet(differ, routeState, currentRouteMap)
			startupCS.ProjectName = projectName
			if hasChanges(startupCS) {
				fmt.Printf("%s - found %d offline change(s), syncing now...\n", projectName, countChanges(startupCS))
				startupCS.Hostname = machineName()
				classifyCtx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
				_ = cl.Classify(classifyCtx, &startupCS)
				cancel()
				a.notifier.PrintChangeSet(startupCS)

				var postmanErr, graphErr error
				var wg sync.WaitGroup
				wg.Add(2)

				go func() {
					defer wg.Done()
					postmanErr = syncPostmanChanges(a.ctx, pClient, postmanStore, postmanState, startupCS, differ.CurrentState())
				}()

				go func() {
					defer wg.Done()
					if gClient == nil {
						return
					}
					graphCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					graphErr = gClient.SaveChangeSet(graphCtx, startupCS)
				}()

				wg.Wait()
				a.notifier.PrintSyncResults(postmanErr, graphErr)
			}
			if err := routeStore.Save(context.Background(), differ.CurrentState()); err != nil {
				return fmt.Errorf("persist route state after startup reconcile: %w", err)
			}

			var w *watcher.Watcher
			if err := runProgressStage(projectName, 3, 3, "Starting file watcher", func() error {
				var err error
				w, err = watcher.New(a.cfg.WatchDir, 250*time.Millisecond)
				if err != nil {
					return fmt.Errorf("create watcher: %w", err)
				}
				return nil
			}); err != nil {
				return err
			}
			fmt.Printf("%s - ✓ Listening for changes (Ctrl+C to stop)\n", projectName)
			startWatchHeartbeat(a.ctx, projectName)

			var syncMu sync.Mutex
			startPendingSyncRetryLoop(a.ctx, projectName, &syncMu, func() error {
				if !hasPendingSync(postmanState) {
					return nil
				}
				retrySet := types.ChangeSet{
					Timestamp:   time.Now().UTC(),
					FilePath:    "pending-retry",
					GitCommit:   bestEffortGitCommit(),
					ProjectName: projectName,
					Hostname:    machineName(),
				}
				if err := syncPostmanChanges(a.ctx, pClient, postmanStore, postmanState, retrySet, differ.CurrentState()); err != nil {
					fmt.Printf("%s - pending sync retry failed: %v\n", projectName, err)
					return nil
				}
				fmt.Printf("%s - ✓ pending sync retry completed\n", projectName)
				return nil
			})
			return w.Start(a.ctx, func(cbCtx context.Context, filePath string) error {
				fmt.Printf("%s - change received: %s\n", projectName, filePath)
				syncMu.Lock()
				defer syncMu.Unlock()

				content, err := os.ReadFile(filePath)
				if err != nil {
					if errors.Is(err, os.ErrNotExist) {
						content = nil
					} else {
						return fmt.Errorf("read changed file %s: %w", filePath, err)
					}
				}

				routes, err := ext.ExtractRoutes(cbCtx, filePath, content)
				if err != nil {
					return fmt.Errorf("extract routes %s: %w", filePath, err)
				}
				if a.cfg.Debug && strings.TrimSpace(extractorAPIKey(a.cfg)) != "" {
					stats := ext.Stats()
					if stats.Attempts != lastPioneerAttemptCount {
						fmt.Printf("%s - ai extractor stats: attempts=%d success=%d failures=%d\n", projectName, stats.Attempts, stats.Successes, stats.Failures)
						if stats.LastError != "" {
							fmt.Printf("%s - ai extractor last error: %s\n", projectName, stats.LastError)
						}
						lastPioneerAttemptCount = stats.Attempts
					}
				}
				cs := differ.Apply(filePath, bestEffortGitCommit(), routes)
				cs.ProjectName = projectName
				cs.Hostname = machineName()

				if hasChanges(cs) {
					classifyCtx, cancel := context.WithTimeout(cbCtx, 10*time.Second)
					_ = cl.Classify(classifyCtx, &cs)
					cancel()
					a.notifier.PrintChangeSet(cs)
				}

				current := differ.CurrentState()
				var postmanErr, graphErr error
				var wg sync.WaitGroup
				if hasChanges(cs) {
					wg.Add(1)
					go func() {
						defer wg.Done()
						postmanErr = syncPostmanChanges(cbCtx, pClient, postmanStore, postmanState, cs, current)
					}()
				}

				wg.Add(1)
				go func() {
					defer wg.Done()
					if gClient == nil || !hasChanges(cs) {
						return
					}
					graphCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					graphErr = gClient.SaveChangeSet(graphCtx, cs)
				}()

				wg.Wait()
				if hasChanges(cs) {
					a.notifier.PrintSyncResults(postmanErr, graphErr)
				}
				if hasChanges(cs) && (postmanErr != nil || graphErr != nil) {
					if err := appendPending(cs); err != nil {
						return fmt.Errorf("append pending changeset: %w", err)
					}
				}
				if err := routeStore.Save(context.Background(), current); err != nil {
					return fmt.Errorf("persist route state: %w", err)
				}
				return nil
			})
		},
	}
}

func (a *App) newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "One-shot scan and sync without watch",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.cfg == nil {
				return fmt.Errorf("config not loaded")
			}
			projectName := deriveProjectName(a.cfg.WatchDir)
			a.project = projectName
			a.notifier.SetPrefix(projectName)
			fmt.Printf("%s - ai extractor provider: %s (configured: %t)\n", projectName, strings.ToLower(strings.TrimSpace(a.cfg.AIExtractorProvider)), strings.TrimSpace(extractorAPIKey(a.cfg)) != "")

			var (
				routeStore     = watcher.NewFileStateStore(routeStatePath)
				routeState     map[string]types.Route
				differ         *diff.Engine
				postmanStore   = postman.NewStateStore(postmanStatePath)
				postmanState   *postman.State
				currentRouteMap map[string]types.Route
				cs             types.ChangeSet
				closeGraph     func()
				postmanErr     error
				graphErr       error
			)

			if err := runProgressStage(projectName, 1, 4, "Loading saved state", func() error {
				var err error
				routeState, err = routeStore.Load(a.ctx)
				if err != nil {
					return fmt.Errorf("load route state: %w", err)
				}
				differ = diff.New(routeState)
				postmanState, err = postmanStore.Load()
				if err != nil {
					return fmt.Errorf("load %s: %w (run `apilot init` first)", postmanStatePath, err)
				}
				return nil
			}); err != nil {
				return err
			}

			if err := runProgressStage(projectName, 2, 4, "Scanning project routes", func() error {
				var err error
				_, _, currentRouteMap, err = scanRoutes(a.ctx, a.cfg)
				return err
			}); err != nil {
				return fmt.Errorf("scan routes: %w", err)
			}

			cs = buildStartupChangeSet(differ, routeState, currentRouteMap)
			cs.ProjectName = projectName
			cs.Hostname = machineName()
			if !hasChanges(cs) && !hasPendingSync(postmanState) {
				fmt.Printf("%s - no route changes and no pending sync items\n", projectName)
				return nil
			}

			if err := runProgressStage(projectName, 3, 4, "Classifying and syncing changes", func() error {
				cl := classifier.New(a.cfg.OpenAIAPIKey)
				pClient := postman.New(a.cfg.PostmanAPIKey)
				client, gClose, err := openGraph(a.ctx, a.cfg)
				if err != nil {
					return err
				}
				closeGraph = gClose

				if hasChanges(cs) {
					classifyCtx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
					_ = cl.Classify(classifyCtx, &cs)
					cancel()
					a.notifier.PrintChangeSet(cs)
				}
				current := differ.CurrentState()
				postmanErr = syncPostmanChanges(a.ctx, pClient, postmanStore, postmanState, cs, current)
				if client != nil && hasChanges(cs) {
					graphCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					graphErr = client.SaveChangeSet(graphCtx, cs)
					cancel()
				}
				return nil
			}); err != nil {
				return err
			}
			if closeGraph != nil {
				defer closeGraph()
			}
			if hasChanges(cs) || postmanErr != nil || graphErr != nil {
				a.notifier.PrintSyncResults(postmanErr, graphErr)
			}
			if err := runProgressStage(projectName, 4, 4, "Persisting sync state", func() error {
				current := differ.CurrentState()
				if err := routeStore.Save(context.Background(), current); err != nil {
					return fmt.Errorf("persist route state: %w", err)
				}
				if hasChanges(cs) && (postmanErr != nil || graphErr != nil) {
					if err := appendPending(cs); err != nil {
						return fmt.Errorf("append pending changeset: %w", err)
					}
				}
				return nil
			}); err != nil {
				return err
			}
			return nil
		},
	}
}

func startWatchHeartbeat(ctx context.Context, projectName string) {
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				fmt.Printf("%s - listening...\n", projectName)
			}
		}
	}()
}

func startPendingSyncRetryLoop(ctx context.Context, projectName string, mu *sync.Mutex, retry func() error) {
	go func() {
		t := time.NewTicker(45 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mu.Lock()
				err := retry()
				mu.Unlock()
				if err != nil {
					fmt.Printf("%s - pending retry loop error: %v\n", projectName, err)
				}
			}
		}
	}()
}

func buildStartupChangeSet(differ *diff.Engine, previous, current map[string]types.Route) types.ChangeSet {
	byFile := map[string][]types.Route{}
	currentFiles := map[string]struct{}{}
	for _, r := range current {
		byFile[r.SourceFile] = append(byFile[r.SourceFile], r)
		currentFiles[r.SourceFile] = struct{}{}
	}

	files := make([]string, 0, len(currentFiles))
	for f := range currentFiles {
		files = append(files, f)
	}
	sort.Strings(files)

	aggregate := types.ChangeSet{
		Timestamp: time.Now().UTC(),
		FilePath:  "startup-rescan",
		GitCommit: bestEffortGitCommit(),
	}

	for _, file := range files {
		cs := differ.Apply(file, aggregate.GitCommit, byFile[file])
		mergeChangeSet(&aggregate, cs)
	}

	prevFiles := map[string]struct{}{}
	for _, r := range previous {
		if strings.TrimSpace(r.SourceFile) == "" {
			continue
		}
		prevFiles[r.SourceFile] = struct{}{}
	}
	for file := range prevFiles {
		if _, exists := currentFiles[file]; exists {
			continue
		}
		cs := differ.Apply(file, aggregate.GitCommit, nil)
		mergeChangeSet(&aggregate, cs)
	}
	return aggregate
}

func mergeChangeSet(dst *types.ChangeSet, src types.ChangeSet) {
	dst.Added = append(dst.Added, src.Added...)
	dst.Modified = append(dst.Modified, src.Modified...)
	dst.Deleted = append(dst.Deleted, src.Deleted...)
}

func countChanges(cs types.ChangeSet) int {
	return len(cs.Added) + len(cs.Modified) + len(cs.Deleted)
}

func (a *App) newDiffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff",
		Short: "Show unsynced pending changes",
		RunE: func(_ *cobra.Command, _ []string) error {
			projectName := "apilot"
			if a.cfg != nil {
				projectName = deriveProjectName(a.cfg.WatchDir)
			}
			var pending []types.ChangeSet
			if err := runProgressStage(projectName, 1, 1, "Loading pending changes", func() error {
				var err error
				pending, err = loadPending()
				if err != nil {
					return fmt.Errorf("load pending changes: %w", err)
				}
				return nil
			}); err != nil {
				return err
			}
			if len(pending) == 0 {
				fmt.Println("No pending unsynced changes.")
				return nil
			}
			for _, cs := range pending {
				a.notifier.PrintChangeSet(cs)
			}
			return nil
		},
	}
}

func (a *App) newHistoryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "history",
		Short: "Show timeline of API changes from Neo4j",
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.cfg == nil {
				return fmt.Errorf("config not loaded")
			}
			projectName := deriveProjectName(a.cfg.WatchDir)
			var history []types.ChangeSet
			if err := runProgressStage(projectName, 1, 2, "Connecting to Neo4j", func() error {
				gClient, closeFn, err := openGraph(a.ctx, a.cfg)
				if err != nil {
					return err
				}
				if gClient == nil {
					return fmt.Errorf("neo4j config missing; cannot load history")
				}
				if closeFn != nil {
					defer closeFn()
				}
				historyCtx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
				defer cancel()
				history, err = gClient.History(historyCtx, 100)
				if err != nil {
					return fmt.Errorf("query history: %w", err)
				}
				return nil
			}); err != nil {
				return err
			}

			if err := runProgressStage(projectName, 2, 2, "Rendering history view", func() error {
				for i := range history {
					if strings.TrimSpace(history[i].ProjectName) == "" || strings.TrimSpace(history[i].ProjectName) == "<nil>" {
						history[i].ProjectName = projectName
					}
				}
				a.notifier.PrintHistory(history)
				return nil
			}); err != nil {
				return err
			}
			return nil
		},
	}
}
