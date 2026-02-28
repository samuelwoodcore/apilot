package graph

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"apilot/internal/types"
)

type Client struct {
	driver neo4j.DriverWithContext
}

func New(ctx context.Context, uri, user, password string) (*Client, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		return nil, fmt.Errorf("create neo4j driver: %w", err)
	}
	if err := driver.VerifyConnectivity(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("verify neo4j connectivity: %w", err)
	}
	return &Client{driver: driver}, nil
}

func (c *Client) Close(ctx context.Context) error {
	return c.driver.Close(ctx)
}

func (c *Client) SaveChangeSet(ctx context.Context, cs types.ChangeSet) error {
	if strings.TrimSpace(cs.ProjectName) == "" {
		cs.ProjectName = "unknown-project"
	}
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		changeID := fmt.Sprintf("%d-%s", cs.Timestamp.UnixNano(), cs.FilePath)
		_, err := tx.Run(ctx, `
			MERGE (c:ChangeSet {id: $id})
			SET c.timestamp = datetime($timestamp),
			    c.timestampUnix = $timestampUnix,
			    c.projectName = $projectName,
			    c.filePath = $filePath,
			    c.gitCommit = $gitCommit,
			    c.hostname = $hostname,
			    c.isBreaking = $isBreaking,
			    c.reason = $reason
		`, map[string]any{
			"id":            changeID,
			"timestamp":     cs.Timestamp.Format(time.RFC3339),
			"timestampUnix": cs.Timestamp.Unix(),
			"projectName":   cs.ProjectName,
			"filePath":      cs.FilePath,
			"gitCommit":     cs.GitCommit,
			"hostname":      cs.Hostname,
			"isBreaking":    cs.IsBreaking,
			"reason":        cs.Reason,
		})
		if err != nil {
			return nil, fmt.Errorf("upsert changeset node: %w", err)
		}

		for _, r := range cs.Added {
			if err := relateRoute(ctx, tx, changeID, "ADDED", r); err != nil {
				return nil, err
			}
		}
		for _, mr := range cs.Modified {
			if err := relateRoute(ctx, tx, changeID, "MODIFIED", mr.After); err != nil {
				return nil, err
			}
			_, err := tx.Run(ctx, `
				MERGE (new:Route {method: $newMethod, path: $newPath})
				SET new.sourceFile = $newSourceFile
				MERGE (old:Route {method: $oldMethod, path: $oldPath})
				SET old.sourceFile = $oldSourceFile
				MERGE (new)-[:SUPERSEDES]->(old)
			`, map[string]any{
				"newMethod":     mr.After.Method,
				"newPath":       mr.After.Path,
				"newSourceFile": mr.After.SourceFile,
				"oldMethod":     mr.Before.Method,
				"oldPath":       mr.Before.Path,
				"oldSourceFile": mr.Before.SourceFile,
			})
			if err != nil {
				return nil, fmt.Errorf("create supersedes relationship: %w", err)
			}
		}
		for _, r := range cs.Deleted {
			if err := relateRoute(ctx, tx, changeID, "DELETED", r); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	if err != nil {
		return fmt.Errorf("write changeset to neo4j: %w", err)
	}
	return nil
}

func (c *Client) History(ctx context.Context, limit int) ([]types.ChangeSet, error) {
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer session.Close(ctx)

	if limit <= 0 {
		limit = 100
	}

	result, err := session.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		rows, err := tx.Run(ctx, `
			MATCH (c:ChangeSet)
			RETURN c.timestampUnix AS tsUnix, c.timestamp AS ts, c.projectName AS projectName, c.filePath AS filePath, c.gitCommit AS gitCommit, c.hostname AS hostname, c.isBreaking AS isBreaking, c.reason AS reason
			ORDER BY c.timestampUnix DESC
			LIMIT $limit
		`, map[string]any{"limit": limit})
		if err != nil {
			return nil, fmt.Errorf("query history: %w", err)
		}

		var out []types.ChangeSet
		for rows.Next(ctx) {
			rec := rows.Record()
			tsUnix, _ := rec.Get("tsUnix")
			ts, _ := rec.Get("ts")
			projectName, _ := rec.Get("projectName")
			filePath, _ := rec.Get("filePath")
			gitCommit, _ := rec.Get("gitCommit")
			hostname, _ := rec.Get("hostname")
			isBreaking, _ := rec.Get("isBreaking")
			reason, _ := rec.Get("reason")

			parsedTS := parseHistoryTime(tsUnix, ts)
			out = append(out, types.ChangeSet{
				Timestamp:   parsedTS,
				ProjectName: fmt.Sprintf("%v", projectName),
				FilePath:    fmt.Sprintf("%v", filePath),
				GitCommit:   fmt.Sprintf("%v", gitCommit),
				Hostname:    fmt.Sprintf("%v", hostname),
				IsBreaking:  isBreaking == true,
				Reason:      fmt.Sprintf("%v", reason),
			})
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate history rows: %w", err)
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}

	typed, ok := result.([]types.ChangeSet)
	if !ok {
		return nil, fmt.Errorf("unexpected history result type")
	}
	return typed, nil
}

func parseHistoryTime(tsUnix any, ts any) time.Time {
	switch v := tsUnix.(type) {
	case int64:
		return time.Unix(v, 0).UTC()
	case int:
		return time.Unix(int64(v), 0).UTC()
	case float64:
		return time.Unix(int64(v), 0).UTC()
	}
	if parsed, err := time.Parse(time.RFC3339, fmt.Sprintf("%v", ts)); err == nil {
		return parsed.UTC()
	}
	return time.Now().UTC()
}

func relateRoute(ctx context.Context, tx neo4j.ManagedTransaction, changeID, rel string, r types.Route) error {
	_, err := tx.Run(ctx, fmt.Sprintf(`
		MATCH (c:ChangeSet {id: $changeID})
		MERGE (route:Route {method: $method, path: $path})
		SET route.sourceFile = $sourceFile, route.lineNumber = $lineNumber
		MERGE (c)-[:%s]->(route)
	`, rel), map[string]any{
		"changeID":   changeID,
		"method":     r.Method,
		"path":       r.Path,
		"sourceFile": r.SourceFile,
		"lineNumber": r.LineNumber,
	})
	if err != nil {
		return fmt.Errorf("relate route (%s): %w", rel, err)
	}
	return nil
}
