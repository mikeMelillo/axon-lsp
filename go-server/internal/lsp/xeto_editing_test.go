package lsp

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
)

func editingSource(s *Server, uri, source string) {
	s.setDocument(uri, source)
	s.manager.UpdateDocument(uri, source)
}

func TestXetoMetadataAndDependencyDiagnostics(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	spec := testFileURI(filepath.Join(root, "control", "types.xeto"))
	data := testFileURI(filepath.Join(root, "control", "example.xetod"))
	manifest := testFileURI(filepath.Join(root, "control", "lib.xeto"))
	for _, uri := range []string{spec, data} {
		editingSource(s, uri, "Panel: Dict <doc:\"existing\", ab>")
		items := requestCompletionItems(t, s, uri, index.Position{Character: 31})
		if item := items["abstract"]; len(items) != 1 || item.InsertText != "abstract" || item.Documentation == "" {
			t.Fatalf("expected the documented abstract marker for %s: %#v", uri, items)
		}
	}
	editingSource(s, manifest, "pragma: Lib <doc:\"Controls\", de>")
	items := requestCompletionItems(t, s, manifest, index.Position{Character: 31})
	if items["depends"].InsertText != "depends: " || len(items) != 1 {
		t.Fatalf("expected Lib instead of Spec metadata: %#v", items)
	}
	editingSource(s, manifest, "pragma: Lib <doc:\"Controls\", >")
	items = requestCompletionItems(t, s, manifest, index.Position{Character: 29})
	if _, ok := items["doc"]; ok {
		t.Fatal("offered a metadata tag already present")
	}
	if _, ok := items["name"]; ok || items["version"].Label == "" {
		t.Fatalf("reserved or missing manifest tags: %#v", items)
	}
	source := "pragma: Lib <doc:\"😀\", depends: {{lib:\"missing.lib\"}, {lib:\"sys\"}}>"
	editingSource(s, manifest, source)
	check := func(want int) {
		t.Helper()
		var output bytes.Buffer
		s.writer = &output
		if err := s.publishOpenDiagnostics(); err != nil {
			t.Fatal(err)
		}
		seenManifest := false
		reader := NewServer(&output, io.Discard)
		for {
			body, err := reader.readMessage()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			var notification struct {
				Params publishDiagnosticsParams `json:"params"`
			}
			if err := json.Unmarshal(body, &notification); err != nil {
				t.Fatal(err)
			}
			p := notification.Params
			if p.Diagnostics == nil {
				t.Fatalf("the LSP requires a diagnostics array so VS Code can clear stale warnings: %s", body)
			}
			if p.URI != manifest {
				if len(p.Diagnostics) != 0 {
					t.Fatalf("dependency warning leaked into a consumer: %#v", p)
				}
				continue
			}
			seenManifest = true
			if len(p.Diagnostics) != want {
				t.Fatalf("manifest diagnostics: %#v", p)
			}
			if want == 1 {
				d := p.Diagnostics[0]
				// The preceding emoji occupies two UTF-16 columns.
				start := strings.Index(source, "missing.lib") - 2
				if d.Severity != 2 || d.Range.Start.Character != start || d.Range.End.Character != start+len("missing.lib") {
					t.Fatalf("diagnostic did not underline the dependency name: %#v", d)
				}
			}
		}
		if !seenManifest {
			t.Fatal("missing manifest diagnostics publication")
		}
	}
	check(1)
	dependency := testFileURI(filepath.Join(root, "missing.lib", "lib.xeto"))
	s.manager.UpdateDocument(dependency, "pragma: Lib")
	check(0)
	s.manager.RemoveDocument(dependency)
	check(1)
}

func TestCompoundSlotCompletionAndDefinition(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	uri := testFileURI(filepath.Join(root, "duct.xeto"))
	editingSource(s, uri, "Duct: ph.points::DuctAirFlowSp {\n  vol\n}")
	items := requestCompletionItems(t, s, uri, index.Position{Line: 1, Character: 5})
	if !strings.Contains(items["volume"].Detail, "ph.points::FluidVolumetricFlowPoint") {
		t.Fatalf("bundled intersection failed to expose volume: %#v", items)
	}
	library := filepath.Join(root, "controls")
	a := testFileURI(filepath.Join(library, "left.xeto"))
	b := testFileURI(filepath.Join(library, "right.xeto"))
	data := testFileURI(filepath.Join(library, "sample.xetod"))
	s.manager.UpdateDocument(testFileURI(filepath.Join(library, "lib.xeto")), "pragma: Lib")
	s.manager.UpdateDocument(a, "Root: Dict { shared: Str }\nLeft: Root { capacity: Number, leftTag }")
	s.manager.UpdateDocument(b, "Right: Root { capacity: Str, rightTag }\nBoth: Left & Right")
	editingSource(s, data, "Both {\n  \n}")
	items = requestCompletionItems(t, s, data, index.Position{Line: 1, Character: 2})
	if items["leftTag"].Label == "" || items["rightTag"].Label == "" || items["shared"].Label == "" || items["capacity"].Label != "" {
		t.Fatalf("expected both branches and the shared slot once, without the conflict: %#v", items)
	}
	editingSource(s, data, "Both {\n  capacity: 5\n}")
	params := textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: data}, Position: index.Position{Line: 1, Character: 4}}
	var locations []index.Location
	namespaceRequest(t, s, "textDocument/definition", params, &locations)
	if len(locations) != 2 || locations[0].URI != a || locations[1].URI != b {
		t.Fatalf("conflict did not retain both declarations: %#v", locations)
	}
	var hover index.Hover
	namespaceRequest(t, s, "textDocument/hover", params, &hover)
	if !strings.Contains(hover.Contents.Value, "Ambiguous") || !strings.Contains(hover.Contents.Value, "controls::Right.capacity") {
		t.Fatalf("conflict not described: %#v", hover)
	}
	s.manager.UpdateDocument(b, "Right: Root { capacity: Str }\nBoth: Left & Right { capacity: Int }")
	namespaceRequest(t, s, "textDocument/definition", params, &locations)
	if len(locations) != 1 || locations[0].URI != b || locations[0].Range.Start.Line != 1 {
		t.Fatalf("local override did not win: %#v", locations)
	}
}

func TestChoiceAndQueryCompletionInLibraryAndDataFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "controls")
	s := newWorkspaceTestServer(t, filepath.Dir(root))
	s.manager.UpdateDocument(testFileURI(filepath.Join(root, "lib.xeto")), "pragma: Lib")
	s.manager.UpdateDocument(testFileURI(filepath.Join(root, "types.xeto")), `Sensor: Dict <abstract>
RoomSensor: Sensor
Tagged: Dict { tag }
TaggedSensor: Tagged & Sensor
Uncertain: Sensor | Tagged
Palette: Choice
Bright: Palette
Crimson: Bright { crimson }
Navy: Palette { navy }
Panel: Dict {
  shade: Palette
  points: Query<of:Sensor>
}
`)
	uri := testFileURI(filepath.Join(root, "panel.xetod"))
	editingSource(s, uri, "Panel {\n  shade: \n}")
	items := requestCompletionItems(t, s, uri, index.Position{Line: 1, Character: 9})
	if len(items) != 2 || items["Crimson"].Label == "" || items["Navy"].Label == "" {
		t.Fatalf("expected concrete choices only: %#v", items)
	}
	bundled := testFileURI(filepath.Join(filepath.Dir(root), "duct.xetod"))
	editingSource(s, bundled, "ph.points::DuctAirFlowSp {\n  ductDeck: \n}")
	items = requestCompletionItems(t, s, bundled, index.Position{Line: 1, Character: 12})
	if len(items) != 3 || items["ph::ColdDuctDeck"].Label == "" {
		t.Fatalf("expected the bundled duct-deck choices across libraries: %#v", items)
	}
	query := "Panel {\n  points: {\n    \n  }\n}"
	for _, tc := range []struct{ filename, source string }{
		{"panel.xetod", query},
		{"more.xeto", strings.Replace(query, "Panel {", "SpecialPanel: Panel {", 1)},
		{"direct.xeto", "Direct: Dict {\n  points: Query<of:Sensor> {\n    \n  }\n}"},
	} {
		at := testFileURI(filepath.Join(root, tc.filename))
		editingSource(s, at, tc.source)
		items = requestCompletionItems(t, s, at, index.Position{Line: 2, Character: 4})
		if len(items) != 2 || items["RoomSensor"].Label == "" || items["TaggedSensor"].Label == "" {
			t.Fatalf("%s: expected concrete, provable query targets: %#v", tc.filename, items)
		}
	}
	editingSource(s, uri, "Panel {\n  points: {\n    controls::RoomSENSOR\n  }\n}")
	items = requestCompletionItems(t, s, uri, index.Position{Line: 2, Character: 19})
	edit := items["controls::RoomSensor"].TextEdit
	if edit == nil || edit.NewText != "controls::RoomSensor" || edit.Range.Start.Character != 4 || edit.Range.End.Character != 24 {
		t.Fatalf("qualified type must replace the complete token: %#v", items)
	}
}
