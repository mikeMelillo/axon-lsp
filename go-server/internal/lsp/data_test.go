package lsp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
)

func TestDataFileConsumesOwningLibraryAndNestedContracts(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	lib := filepath.Join(root, "lighting")
	types := testFileURI(filepath.Join(lib, "types.xeto"))
	s.manager.UpdateDocument(testFileURI(filepath.Join(lib, "lib.xeto")), "pragma: Lib")
	s.manager.UpdateDocument(types, "Mode: Enum {\n auto\n manual\n}\nControls: Dict {\n // Operating mode\n mode: Mode\n}\nBuild: Dict {\n controls: Controls\n}")
	uri := testFileURI(filepath.Join(lib, "data", "build.xetod"))
	set := func(source string) { s.setDocument(uri, source); s.manager.UpdateDocument(uri, source) }
	set("Build {\n controls: {\n   mo\n }\n}")
	items := requestCompletionItems(t, s, uri, index.Position{Line: 2, Character: 5})
	if items["mode"].Detail != "Mode · lighting::Controls" {
		t.Fatalf("nested completion: %#v", items)
	}
	set("lighting::Build {\n controls: {\n   mode: \"a\n }\n}")
	items = requestCompletionItems(t, s, uri, index.Position{Line: 2, Character: 11})
	if items["auto"].InsertText != "auto" || len(items) != 1 {
		t.Fatalf("quoted enum value completion: %#v", items)
	}
	set("lighting::Build {\n controls: {\n   mode: \"auto\"\n }\n}")
	params := textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: index.Position{Line: 2, Character: 5}}
	var defs []index.Location
	namespaceRequest(t, s, "textDocument/definition", params, &defs)
	if len(defs) != 1 || defs[0].URI != types || defs[0].Range.Start.Line != 6 {
		t.Fatalf("wrong data target: %#v", defs)
	}
	var hover index.Hover
	namespaceRequest(t, s, "textDocument/hover", params, &hover)
	if !strings.Contains(hover.Contents.Value, "Operating mode") {
		t.Fatalf("wrong hover: %#v", hover)
	}
	var semantic struct{ Data []int }
	namespaceRequest(t, s, "textDocument/semanticTokens/full", params, &semantic)
	if len(semantic.Data) != 15 {
		t.Fatalf("expected type and two resolved properties: %v", semantic.Data)
	}
	var outline []index.DocumentSymbol
	namespaceRequest(t, s, "textDocument/documentSymbol", params, &outline)
	if len(outline) != 1 || outline[0].Name != "lighting::Build" || outline[0].Children == nil {
		t.Fatalf("missing instance outline: %#v", outline)
	}
	if got := s.manager.GetWorkspaceSymbols("lighting::Build"); len(got) != 1 || got[0].Location.URI != types {
		t.Fatalf("instance polluted workspace search: %#v", got)
	}
}
