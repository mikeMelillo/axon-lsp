package index

import (
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/cache"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
)

func TestAirFlowContractAcrossLibraryProviders(t *testing.T) {
	m, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	const caller = "file:///work/control/funcs.xeto"
	m.UpdateDocument("file:///work/control/lib.xeto", `pragma: Lib <depends: { {lib:"ph.points"} }>`)
	m.UpdateDocument(caller, "+Funcs {\n checkFlow: Func { point: ph.points::AirFlowSp, returns: Bool }\n}")
	const qname = "ph.points::AirFlowSp"
	sites := m.XetoSites(caller, "AirFlowSp")
	if len(sites) != 1 || sites[0].Qualified() != qname || sites[0].Base != "FluidVolumetricFlowSp" || sites[0].Doc != "Setpoint for volumetric air flow" {
		t.Fatalf("missing imported source declaration: %#v", sites)
	}
	bundled := sites[0]
	text, ok := cache.XetoSource(bundled.URI)
	if !ok || !strings.HasPrefix(strings.Split(text, "\n")[bundled.Line], "AirFlowSp :") {
		t.Fatal("bundled navigation did not land on air.xeto declaration")
	}
	if relation := m.TypeRelation(typeinfo.Ref{Name: "ph.points::DuctAirFlowSp", URI: caller}, typeinfo.Ref{Name: "AirFlowSp", URI: caller}); relation != typeinfo.Compatible {
		t.Fatalf("declared subclass not accepted: %v", relation)
	}
	const local = "file:///work/ph.points/air.xeto"
	m.UpdateDocument("file:///work/ph.points/lib.xeto", "pragma: Lib")
	m.UpdateDocument(local, "// Local setpoint\nAirFlowSp: Dict")
	m.UpdateDocument("file:///work/acme/lib.xeto", "pragma: Lib")
	m.UpdateDocument("file:///work/acme/other.xeto", "AirFlowSp: Dict")
	if sites := m.XetoSites(caller, qname); len(sites) != 1 || sites[0].URI != local {
		t.Fatalf("local override missing: %#v", sites)
	}
	results := m.GetWorkspaceSymbols("AirFlowSp")
	names := map[string]int{}
	for _, item := range results {
		if item.Name == "AirFlowSp" {
			names[item.ContainerName]++
		}
	}
	if len(names) != 2 || names["ph.points"] != 1 || names["acme"] != 1 {
		t.Fatalf("wrong qualified winners: %#v", results)
	}
	if results := m.GetWorkspaceSymbols(qname); len(results) != 1 || results[0].Location.URI != local {
		t.Fatalf("qualified search: %#v", results)
	}
	if len(m.DuplicateDiagnostics()) != 0 {
		t.Fatal("copies or unrelated libraries flagged as duplicates")
	}
	m.RemoveDocument(local)
	if sites := m.XetoSites(caller, qname); len(sites) != 0 {
		t.Fatal("partial workspace library filled from bundle")
	}
	m.RemoveDocument("file:///work/ph.points/lib.xeto")
	if sites := m.XetoSites(caller, qname); len(sites) != 1 || sites[0] != bundled {
		t.Fatal("bundled provider not restored")
	}
}

func TestDuplicateDeclarationsPreserveAllLocations(t *testing.T) {
	m, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	const a = "file:///work/acme/a.xeto"
	const b = "file:///work/acme/b.xeto"
	m.UpdateDocument("file:///work/acme/lib.xeto", "pragma: Lib")
	source := "AirFlowSp: Dict\n+Funcs {\n  checkFlow: Func {}\n}"
	m.UpdateDocument(a, source)
	m.UpdateDocument(b, source+"\n+Funcs { checkFlow: Func {} }")
	for _, name := range []string{"AirFlowSp", "checkFlow"} {
		want := 2
		if name == "checkFlow" {
			want = 3
		}
		locs := m.XetoDefinitions(a, name)
		if len(locs) != want {
			t.Fatalf("%s: %#v", name, locs)
		}
		if hits := m.GetWorkspaceSymbols("acme::" + name); len(hits) != 1 {
			t.Fatalf("expected one search row, got %#v", hits)
		}
		for _, loc := range locs {
			found := false
			for _, d := range m.DuplicateDiagnostics()[loc.URI] {
				if d.Range == loc.Range && d.Message == "Duplicate declaration of acme::"+name && d.Severity == 1 && len(d.RelatedInformation) == want-1 {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing linked error at %#v", loc)
			}
		}
	}
	m.UpdateDocument(b, "Another: Dict\n+Funcs {\n otherFunc: Func {}\n}")
	if len(m.DuplicateDiagnostics()) != 0 || len(m.XetoDefinitions(b, "checkFlow")) != 1 {
		t.Fatal("rename left stale duplicate diagnostics or targets")
	}
}
