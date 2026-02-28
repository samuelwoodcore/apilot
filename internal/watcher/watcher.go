package watcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"apilot/internal/types"
)

const defaultDebounce = 500 * time.Millisecond

type Callback func(ctx context.Context, filePath string) error

type Watcher struct {
	rootDir   string
	debounce  time.Duration
	fsWatcher *fsnotify.Watcher
}

func New(rootDir string, debounce time.Duration) (*Watcher, error) {
	if rootDir == "" {
		return nil, fmt.Errorf("rootDir cannot be empty")
	}
	if debounce <= 0 {
		debounce = defaultDebounce
	}

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create fsnotify watcher: %w", err)
	}

	return &Watcher{
		rootDir:   rootDir,
		debounce:  debounce,
		fsWatcher: fsw,
	}, nil
}

func (w *Watcher) Start(ctx context.Context, callback Callback) error {
	if callback == nil {
		return fmt.Errorf("callback cannot be nil")
	}
	defer w.fsWatcher.Close()

	if err := w.addDirRecursive(w.rootDir); err != nil {
		return fmt.Errorf("add recursive watches: %w", err)
	}

	var timers sync.Map

	for {
		select {
		case <-ctx.Done():
			return nil
		case evt, ok := <-w.fsWatcher.Events:
			if !ok {
				return fmt.Errorf("watcher events channel closed")
			}

			if evt.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(evt.Name); err == nil && st.IsDir() {
					_ = w.addDirRecursive(evt.Name)
					continue
				}
			}

			if !shouldProcess(evt) {
				continue
			}

			if old, ok := timers.Load(evt.Name); ok {
				old.(*time.Timer).Stop()
			}

			filePath := evt.Name
			t := time.AfterFunc(w.debounce, func() {
				_ = callback(ctx, filePath)
			})
			timers.Store(evt.Name, t)
		case err, ok := <-w.fsWatcher.Errors:
			if !ok {
				return fmt.Errorf("watcher errors channel closed")
			}
			if !errors.Is(err, os.ErrClosed) {
				return fmt.Errorf("watcher event error: %w", err)
			}
		}
	}
}

func (w *Watcher) addDirRecursive(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() {
			return nil
		}

		base := filepath.Base(path)
		if strings.HasPrefix(base, ".") && base != "." && base != ".." && path != w.rootDir {
			return filepath.SkipDir
		}
		if base == "vendor" || base == "node_modules" {
			return filepath.SkipDir
		}

		if err := w.fsWatcher.Add(path); err != nil {
			return fmt.Errorf("add watcher for %s: %w", path, err)
		}
		return nil
	})
}

func shouldProcess(evt fsnotify.Event) bool {
	if !isSupportedFile(evt.Name) {
		return false
	}

	if evt.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
		return false
	}

	return true
}

func isSupportedFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go", ".js", ".ts", ".py":
		return true
	default:
		return false
	}
}

type StateStore interface {
	Load(ctx context.Context) (map[string]types.Route, error)
	Save(ctx context.Context, state map[string]types.Route) error
}

type FileStateStore struct {
	path string
	mu   sync.Mutex
}

func NewFileStateStore(path string) *FileStateStore {
	return &FileStateStore{path: path}
}

func (s *FileStateStore) Load(_ context.Context) (map[string]types.Route, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := map[string]types.Route{}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state file %s: %w", s.path, err)
	}
	if len(b) == 0 {
		return state, nil
	}

	if err := json.Unmarshal(b, &state); err != nil {
		return nil, fmt.Errorf("unmarshal state file %s: %w", s.path, err)
	}
	return state, nil
}

func (s *FileStateStore) Save(_ context.Context, state map[string]types.Route) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}

	tmp := s.path + ".tmp"
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}

	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("write state temp file: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("replace state file: %w", err)
	}
	return nil
}
