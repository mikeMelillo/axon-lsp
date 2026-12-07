package lsp

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
)

func TestResolutionContextReportsSelectedCopyFromArchive(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	archive := filepath.Join(external, "ph.points.xetolib")
	var contents bytes.Buffer
	w := zip.NewWriter(&contents)
	for _, entry := range []struct{ path, source string }{
		{"ph.points/lib.xeto", "pragma: Lib"},
		{"ph.points/air.xeto", "AirFlowSp: Dict"},
	} {
		f, err := w.Create(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(entry.source)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, contents.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := newWorkspaceTestServer(t, root)
	s.settings.ExternalPaths = []string{external}
	s.refreshWorkspaceIndexes()
	got := s.manager.XetoDefinitions("", "ph.points::AirFlowSp")
	if len(got) != 1 {
		t.Fatalf("expected one archive definition: %#v", got)
	}
	archiveDocument := got[0].URI

	editableRoot := filepath.Join(root, "ph.points")
	manifest := testFileURI(filepath.Join(editableRoot, "lib.xeto"))
	editable := testFileURI(filepath.Join(editableRoot, "air.xeto"))
	s.manager.UpdateDocument(manifest, "pragma: Lib")
	s.manager.UpdateDocument(editable, "AirFlowSp: Dict")
	read := func(uri string) index.ResolutionContext {
		t.Helper()
		var snapshot index.ResolutionContext
		namespaceRequest(t, s, "axonLsp/resolutionContext", documentSymbolParams{
			TextDocument: textDocumentIdentifier{URI: uri},
		}, &snapshot)
		return snapshot
	}
	snapshot := read(archiveDocument)
	if snapshot.Library != "ph.points" || snapshot.Current == nil ||
		snapshot.Current.Location != archive || snapshot.Current.Kind != "External archive" {
		t.Fatalf("archive origin not reported: %#v", snapshot)
	}
	if len(snapshot.Candidates) != 1 || snapshot.Candidates[0].Location != editableRoot ||
		snapshot.Candidates[0].Kind != "Workspace source" {
		t.Fatalf("archive view did not show the same winner as navigation: %#v", snapshot.Candidates)
	}
	if defs := s.manager.XetoDefinitions(archiveDocument, "AirFlowSp"); len(defs) != 1 || defs[0].URI != editable {
		t.Fatalf("wrong navigation target: %#v", defs)
	}
	if len(snapshot.WorkspaceRoots) != 1 || snapshot.WorkspaceRoots[0] != root ||
		len(snapshot.ExternalRoots) != 1 || snapshot.ExternalRoots[0] != external || !snapshot.Bundled {
		t.Fatalf("wrong search roots: %#v", snapshot)
	}
	data := testFileURI(filepath.Join(editableRoot, "fixtures", "duct.xetod"))
	if snapshot := read(data); snapshot.Library != "ph.points" || snapshot.Current == nil || snapshot.Current.Location != editableRoot {
		t.Fatalf("data file did not inherit its owning library: %#v", snapshot)
	}
	s.manager.RemoveDocument(manifest)
	s.manager.RemoveDocument(editable)
	if snapshot := read(archiveDocument); len(snapshot.Candidates) != 1 || snapshot.Candidates[0].Location != archive {
		t.Fatalf("status did not fall back after removing the workspace copy: %#v", snapshot)
	}
}
