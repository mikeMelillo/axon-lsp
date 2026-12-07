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

func namespaceRequest(t *testing.T, s *Server, method string, params any, result any) {
	t.Helper()
	out := &bytes.Buffer{}
	s.writer = out
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.handle(requestMessage{ID: json.RawMessage("1"), Method: method, Params: raw}); err != nil {
		t.Fatal(err)
	}
	payload, err := NewServer(out, io.Discard).readMessage()
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result json.RawMessage `json:"result"`
	}
	if err = json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(response.Result, result); err != nil {
		t.Fatalf("%s: %s: %v", method, payload, err)
	}
}

func TestHostContractEditorRequests(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	uri := testFileURI(filepath.Join(root, "check.xeto"))
	doc := "+Funcs {\n checkFlow: Func { point: ph.points::AirFlowSp, returns: Bool }\n}"
	s.setDocument(uri, doc)
	s.manager.UpdateDocument(uri, doc)
	pos := index.Position{Line: 1, Character: strings.Index(strings.Split(doc, "\n")[1], "AirFlowSp") + 2}
	params := textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: pos}
	var hits []index.Location
	namespaceRequest(t, s, "textDocument/definition", params, &hits)
	if len(hits) != 1 || !strings.HasSuffix(hits[0].URI, "/ph.points/air.xeto") || hits[0].Range.Start.Line != 19 {
		t.Fatalf("wrong bundled target: %#v", hits)
	}
	var hover index.Hover
	namespaceRequest(t, s, "textDocument/hover", params, &hover)
	for _, want := range []string{"ph.points::AirFlowSp", "FluidVolumetricFlowSp", "Setpoint for volumetric air flow"} {
		if !strings.Contains(hover.Contents.Value, want) {
			t.Fatalf("missing %s in %#v", want, hover)
		}
	}
	if items := requestCompletionItems(t, s, uri, pos); items["AirFlowSp"].Detail != "ph.points::AirFlowSp" {
		t.Fatal("no qualified type completion")
	}
	// Follow the declared base from a read-only bundled document, even if it
	// hasn't yet been sent via didOpen.
	params.TextDocument.URI = hits[0].URI
	params.Position = index.Position{Line: 19, Character: 18}
	namespaceRequest(t, s, "textDocument/definition", params, &hits)
	if len(hits) != 1 || !strings.HasSuffix(hits[0].URI, "/ph.points/fluid.xeto") {
		t.Fatalf("wrong base target: %#v", hits)
	}
}

func TestInheritedSlotEditorRequests(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	uri := testFileURI(filepath.Join(root, "duct.xeto"))
	setSource := func(source string) {
		s.setDocument(uri, source)
		s.manager.UpdateDocument(uri, source)
	}
	setSource("CustomDuct: ph.points::DuctAirFlowSp {\n  ductDeck: Str\n  u\n}")
	items := requestCompletionItems(t, s, uri, index.Position{Line: 2, Character: 3})
	if item := items["unit"]; item.Detail != "Unit · ph.points::AirFlowSp" || item.InsertText != "unit: " {
		t.Fatalf("missing inherited unit completion: %#v", items)
	}
	items = requestCompletionItems(t, s, uri, index.Position{Line: 2, Character: 2})
	if _, ok := items["ductDeck"]; ok {
		t.Fatal("already declared ductDeck was suggested")
	}
	setSource("CustomDuct: ph.points::DuctAirFlowSp {\n  // Site-specific units\n  unit: Unit \"cfm\"\n  nested: Dict {\n    fake: Str\n  }\n}")
	symbols := s.manager.GetDocumentSymbols(uri)
	if len(symbols) != 1 {
		t.Fatalf("unexpected outline: %#v", symbols)
	}
	children, ok := symbols[0].Children.([]index.DocumentSymbol)
	if !ok || len(children) != 2 || children[0].Name != "unit" || children[1].Name != "nested" {
		t.Fatalf("unexpected slot outline: %#v", symbols[0].Children)
	}
	params := textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: uri}, Position: index.Position{Line: 2, Character: 3}}
	var definitions []index.Location
	namespaceRequest(t, s, "textDocument/definition", params, &definitions)
	if len(definitions) != 1 || !strings.HasSuffix(definitions[0].URI, "/ph.points/air.xeto") || definitions[0].Range.Start.Line != 21 {
		t.Fatalf("unexpected inherited slot target: %#v", definitions)
	}
	var hover index.Hover
	namespaceRequest(t, s, "textDocument/hover", params, &hover)
	if !strings.Contains(hover.Contents.Value, "ph.points::AirFlowSp.unit") {
		t.Fatalf("unexpected inherited slot hover: %#v", hover)
	}
}

func TestDuplicateNotificationsClearBothFiles(t *testing.T) {
	root := t.TempDir()
	s := newWorkspaceTestServer(t, root)
	path := func(name string) string { return testFileURI(filepath.Join(root, "ph.points", name+".xeto")) }
	s.manager.UpdateDocument(path("lib"), "pragma: Lib")
	source := "AirFlowSp: Dict\n+Funcs {\n checkFlow: Func {}\n}"
	a, b := path("a"), path("b")
	s.manager.UpdateDocument(a, source) // indexed but not open
	s.manager.UpdateDocument(b, source)
	s.setDocument(b, source)
	var targets []index.Location
	params := textDocumentPositionParams{TextDocument: textDocumentIdentifier{URI: b}, Position: index.Position{Line: 2, Character: 3}}
	namespaceRequest(t, s, "textDocument/definition", params, &targets)
	if len(targets) != 2 || targets[0].URI != a || targets[1].URI != b {
		t.Fatalf("expected both function declarations: %#v", targets)
	}
	check := func(want int) {
		t.Helper()
		out := &bytes.Buffer{}
		s.writer = out
		if err := s.publishOpenDiagnostics(); err != nil {
			t.Fatal(err)
		}
		reader := NewServer(out, io.Discard)
		seen := map[string]bool{}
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
			if err = json.Unmarshal(body, &notification); err != nil {
				t.Fatal(err)
			}
			p := notification.Params
			seen[p.URI] = true
			if len(p.Diagnostics) != want {
				t.Fatalf("unexpected diagnostics: %s", body)
			}
			for _, d := range p.Diagnostics {
				if len(d.RelatedInformation) != 1 || d.RelatedInformation[0].Location.URI == p.URI {
					t.Fatalf("missing cross-file link: %s", body)
				}
			}
		}
		if !seen[a] || !seen[b] {
			t.Fatalf("both files must update: %#v", seen)
		}
	}
	check(2)
	s.setDocument(b, "Other: Dict")
	s.manager.UpdateDocument(b, "Other: Dict")
	check(0)
}
