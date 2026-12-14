package review

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/diag"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
)

const maxSourceBytes = 2 << 20

type Config struct {
	Workspace            string
	AdditionalWorkspaces []string
	ExternalPaths        []string
	Mode                 index.Mode
	IgnoreBundledXeto    bool
	WarnMissingArguments bool
}

// Workspace owns a private, reusable index. Each draft is installed only for
// the duration of a serialized check, then rolled back to the saved source.
type Workspace struct {
	mu        sync.Mutex
	root      *os.Root
	manager   *index.Manager
	workspace []index.ScanRoot
	explicit  []index.ScanRoot
	extra     []index.ScanRoot
	state     index.SourceState
	options   diag.DocumentOptions
}

func Open(config Config) (*Workspace, error) {
	if config.Workspace == "" {
		return nil, errors.New("--workspace is required")
	}
	path, err := filepath.Abs(config.Workspace)
	if err != nil {
		return nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	manager, err := index.NewManager()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	manager.SetMode(config.Mode)
	if config.IgnoreBundledXeto {
		manager.SetIgnoreBundledXetoCache(true)
	}
	w := &Workspace{
		root: root, manager: manager,
		workspace: []index.ScanRoot{{Path: path, Kind: index.ScanRootWorkspace, Label: "workspace"}},
		options:   diag.DocumentOptions{WarnMissingArguments: config.WarnMissingArguments, IncludeMissingBraces: true},
	}
	for _, extra := range config.AdditionalWorkspaces {
		w.workspace = append(w.workspace, index.ScanRoot{Path: absoluteFrom(path, extra), Kind: index.ScanRootWorkspace, Label: "workspace"})
	}
	for _, extra := range config.ExternalPaths {
		w.explicit = append(w.explicit, index.ScanRoot{Path: absoluteFrom(path, extra), Kind: index.ScanRootExternal})
	}
	return w, nil
}

func (w *Workspace) Close() error { return w.root.Close() }

type Result struct {
	Path        string             `json:"path"`
	Draft       bool               `json:"draft"`
	Diagnostics []index.Diagnostic `json:"diagnostics"`
}

func (w *Workspace) Check(ctx context.Context, path string, source *string) (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	path, err := validPath(path)
	if err != nil {
		return Result{}, err
	}
	if source != nil && len(*source) > maxSourceBytes {
		return Result{}, errors.New("draft exceeds 2 MiB")
	}
	saved, exists, err := w.savedSource(path)
	if err != nil {
		return Result{}, err
	}
	if !exists && source == nil {
		return Result{}, fmt.Errorf("saved source %q does not exist; supply source for a draft", path)
	}
	absolute := filepath.Join(w.root.Name(), path)
	w.refresh(absolute)
	_, indexed := w.state[absolute]
	uri := index.SourceURI(absolute)
	text := saved
	if source != nil {
		text = *source
	}
	w.manager.UpdateDocument(uri, text)
	defer func() {
		w.manager.ClearReferencesForURI(uri)
		if !indexed || !exists {
			w.manager.RemoveDocument(uri)
			if indexed {
				w.state = nil // The file appeared between reading and scanning; refresh next call.
			}
		} else if source != nil {
			w.manager.UpdateDocument(uri, saved)
		}
	}()
	diagnostics := diag.CheckDocument(uri, text, nil, w.manager, w.options)
	slices.SortStableFunc(diagnostics, func(a, b index.Diagnostic) int {
		if a.Range.Start.Line != b.Range.Start.Line {
			return a.Range.Start.Line - b.Range.Start.Line
		}
		if a.Range.Start.Character != b.Range.Start.Character {
			return a.Range.Start.Character - b.Range.Start.Character
		}
		return strings.Compare(a.Message, b.Message)
	})
	return Result{Path: filepath.ToSlash(path), Draft: source != nil, Diagnostics: diagnostics}, nil
}

type Resolution struct {
	Path       string            `json:"path"`
	PropsFiles []string          `json:"propsFiles"`
	PropsRoots map[string]string `json:"propsRoots"`
	index.ResolutionContext
}

func (w *Workspace) Resolve(ctx context.Context, path string) (Resolution, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Resolution{}, err
	}
	path, err := validPath(path)
	if err != nil {
		return Resolution{}, err
	}
	if _, err := w.root.Stat(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Resolution{}, err
	}
	absolute := filepath.Join(w.root.Name(), path)
	files, roots := w.refresh(absolute)
	return Resolution{
		Path: filepath.ToSlash(path), PropsFiles: files, PropsRoots: roots,
		ResolutionContext: w.manager.Resolution(index.SourceURI(absolute)),
	}, nil
}

func validPath(path string) (string, error) {
	path = filepath.FromSlash(path)
	if !filepath.IsLocal(path) {
		return "", errors.New("path must be relative to the configured workspace")
	}
	path = filepath.Clean(path)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".axon", ".trio", ".xeto", ".xetod":
		return path, nil
	default:
		return "", errors.New("path must end in .axon, .trio, .xeto, or .xetod")
	}
}

func (w *Workspace) savedSource(path string) (string, bool, error) {
	info, err := w.root.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSourceBytes {
		return "", false, fmt.Errorf("%q must be a regular source file no larger than 2 MiB", path)
	}
	file, err := w.root.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSourceBytes+1))
	if len(data) > maxSourceBytes {
		return "", false, fmt.Errorf("%q exceeds 2 MiB", path)
	}
	return string(data), true, err
}

func (w *Workspace) refresh(path string) ([]string, map[string]string) {
	dirs := []string{filepath.Dir(path)}
	for _, root := range w.workspace {
		dirs = append(dirs, root.Path)
	}
	files, discovered := propsRoots(dirs)
	extra := slices.Clone(w.explicit)
	origins := map[string]string{}
	seen := map[string]bool{}
	for _, root := range w.explicit {
		seen[root.Path] = true
	}
	for _, root := range discovered {
		if seen[root.path] {
			continue
		}
		origins[root.path] = root.props
		extra = append(extra, index.ScanRoot{Path: root.path, Kind: index.ScanRootExternal})
	}
	state := index.SnapshotSources(append(slices.Clone(w.workspace), extra...))
	if w.state == nil || !slices.Equal(extra, w.extra) || !state.SameAs(w.state) {
		w.manager.SetWorkspaceRoots(w.workspace)
		w.manager.SetExtraRoots(extra)
		w.state, w.extra = state, extra
	}
	return files, origins
}
