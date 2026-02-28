package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"apilot/internal/postman"
	"apilot/internal/types"
)

func syncPostmanChanges(
	ctx context.Context,
	client postman.Client,
	store *postman.StateStore,
	state *postman.State,
	cs types.ChangeSet,
	currentRoutes map[string]types.Route,
) error {
	var errs []string
	attempted := map[string]struct{}{}

	for _, r := range cs.Added {
		attempted[routeKey(r)] = struct{}{}
		if err := syncRouteUpsert(ctx, client, state, r); err != nil {
			errs = append(errs, err.Error())
		}
	}
	for _, r := range cs.Modified {
		attempted[routeKey(r.After)] = struct{}{}
		if err := syncRouteUpsert(ctx, client, state, r.After); err != nil {
			errs = append(errs, err.Error())
		}
	}
	for _, r := range cs.Deleted {
		attempted[routeKey(r)] = struct{}{}
		if err := syncRouteDelete(ctx, client, state, routeKey(r)); err != nil {
			errs = append(errs, err.Error())
		}
	}

	for key, routeSync := range state.Routes {
		if _, alreadyTried := attempted[key]; alreadyTried {
			continue
		}
		if !routeSync.PendingSync {
			continue
		}
		route, exists := currentRoutes[key]
		if !exists {
			if err := syncRouteDelete(ctx, client, state, key); err != nil {
				errs = append(errs, err.Error())
			}
			continue
		}
		if err := syncRouteUpsert(ctx, client, state, route); err != nil {
			errs = append(errs, err.Error())
		}
	}

	state.LastSyncedAt = time.Now().UTC()
	if err := store.Save(state); err != nil {
		return fmt.Errorf("save postman state: %w", err)
	}
	if len(errs) > 0 {
		return fmt.Errorf(strings.Join(errs, "; "))
	}
	return nil
}

func syncRouteUpsert(ctx context.Context, client postman.Client, state *postman.State, route types.Route) error {
	key := routeKey(route)
	hash, err := postman.RouteHash(route)
	if err != nil {
		return err
	}

	entry, exists := state.Routes[key]
	if exists && entry.LastHash == hash && !entry.PendingSync {
		return nil
	}

	if exists && entry.PostmanRequestID != "" {
		err := client.UpdateRequest(ctx, state.CollectionID, entry.PostmanRequestID, route)
		if err != nil {
			entry.PendingSync = true
			entry.LastError = err.Error()
			state.Routes[key] = entry
			return err
		}
		entry.LastHash = hash
		entry.SyncedAt = time.Now().UTC()
		entry.PendingSync = false
		entry.LastError = ""
		state.Routes[key] = entry
		return nil
	}

	requestID, err := client.AddRequest(ctx, state.CollectionID, route)
	if err != nil {
		state.Routes[key] = postman.RouteSyncState{
			PostmanRequestID: "",
			LastHash:         hash,
			SyncedAt:         time.Now().UTC(),
			PendingSync:      true,
			LastError:        err.Error(),
		}
		return err
	}

	state.Routes[key] = postman.RouteSyncState{
		PostmanRequestID: requestID,
		LastHash:         hash,
		SyncedAt:         time.Now().UTC(),
		PendingSync:      false,
	}
	return nil
}

func syncRouteDelete(ctx context.Context, client postman.Client, state *postman.State, routeKey string) error {
	entry, exists := state.Routes[routeKey]
	if !exists || entry.PostmanRequestID == "" {
		delete(state.Routes, routeKey)
		return nil
	}

	err := client.DeleteRequest(ctx, state.CollectionID, entry.PostmanRequestID)
	if err != nil {
		entry.PendingSync = true
		entry.LastError = err.Error()
		state.Routes[routeKey] = entry
		return err
	}
	delete(state.Routes, routeKey)
	return nil
}

func hasPendingSync(state *postman.State) bool {
	if state == nil {
		return false
	}
	for _, route := range state.Routes {
		if route.PendingSync {
			return true
		}
	}
	return false
}
