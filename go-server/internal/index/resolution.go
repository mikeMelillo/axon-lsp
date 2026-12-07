package index

import (
	"sort"
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
)

type ResolutionProvider struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Version  string `json:"version,omitempty"`
}

type ResolutionContext struct {
	WorkspaceRoots []string             `json:"workspaceRoots"`
	ExternalRoots  []string             `json:"externalRoots"`
	Bundled        bool                 `json:"bundled"`
	Library        string               `json:"library,omitempty"`
	Current        *ResolutionProvider  `json:"current,omitempty"`
	Candidates     []ResolutionProvider `json:"candidates,omitempty"`
}

// Resolution reports the roots and library selection already used by the
// index. It does not scan the filesystem or select a new project.
func (m *Manager) Resolution(uri string) ResolutionContext {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := ResolutionContext{WorkspaceRoots: []string{}, ExternalRoots: []string{}, Bundled: !m.ignoreBundledXetoCache}
	for _, root := range m.workspaceRoots {
		result.WorkspaceRoots = append(result.WorkspaceRoots, root.Path)
	}
	for _, root := range m.extraRoots {
		result.ExternalRoots = append(result.ExternalRoots, root.Path)
	}
	uri = normalizeSourceURI(uri)
	current, candidates := m.typeCatalog.LibraryCopies(uri)
	if current.Name == "" {
		current, candidates = m.typeCatalog.LibraryCopies(m.manifestContextLocked(uri))
	}
	if current.Name == "" {
		return result
	}
	result.Library = current.Name
	source := m.resolutionProviderLocked(current)
	result.Current = &source
	for _, lib := range candidates {
		result.Candidates = append(result.Candidates, m.resolutionProviderLocked(lib))
	}
	sort.Slice(result.Candidates, func(i, j int) bool { return result.Candidates[i].Location < result.Candidates[j].Location })
	return result
}

func (m *Manager) resolutionProviderLocked(lib typeinfo.LibraryCopy) ResolutionProvider {
	uri := lib.URI
	if owner := m.archiveOwners[uri]; owner != "" {
		kind := "Workspace archive"
		if m.archives[owner].origin == OriginExternal {
			kind = "External archive"
		}
		return ResolutionProvider{Kind: kind, Location: pathFromURI(owner), Version: lib.Version}
	}
	if strings.HasPrefix(uri, "axon-ext:/") {
		return ResolutionProvider{Kind: "Bundled library", Location: uriDirectory(uri), Version: lib.Version}
	}
	kind := "Workspace source"
	if _, origin := m.classifyPathLocked(pathFromURI(uri)); origin == OriginExternal {
		kind = "External source"
	}
	return ResolutionProvider{Kind: kind, Location: pathFromURI(lib.Provider), Version: lib.Version}
}
