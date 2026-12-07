package xeto

import (
	"strings"
	"testing"
)

func TestDocumentSharedViewsAndRecovery(t *testing.T) {
	d := ParseDocument(`pragma: Lib <depends: {{lib:"ph.points", versions: BuildVar "ph.depend"}}>
Bad: Str "unterminated
Cross: ph.points::AirFlowSp & sys::Dict <doc:"😀", abstract> {
  // A site name
  site: Str
}
+ Funcs {
  empty: Func
  actual: sys::Func { returns: Str
    <axon:----
    // ---->
    "---->"
    ---->
  }
}
`)
	manifest, deps, supported := d.ManifestDependencies()
	if !manifest || !supported || len(deps) != 1 || deps[0].Name != "ph.points" || d.Text(deps[0].Range) != `"ph.points"` {
		t.Fatalf("manifest lost the literal dependency: %v %#v %v", manifest, deps, supported)
	}
	cross := d.Members[2]
	if d.Text(cross.Name) != "Cross" || len(cross.Type.Operands) != 2 || d.Text(cross.Type.Operands[1]) != "sys::Dict" || d.Text(cross.Type.Operators[0]) != "&" {
		t.Fatalf("incomplete preceding line swallowed compound declaration: %#v", cross)
	}
	meta := d.Blocks[cross.Metadata[0]]
	if len(meta.Members) != 2 || !meta.Members[1].Marker || d.Text(meta.Members[0].Value) != `"😀"` {
		t.Fatalf("metadata lost structure or scalar range: %#v", meta)
	}
	projected := d.Nominal("fixture")
	if projected.Complete || len(projected.Types) != 2 || len(projected.Slots) != 1 || projected.Slots[0].Doc != "A site name" {
		t.Fatalf("nominal projection diverged from shared syntax: %#v", projected)
	}
	fns := d.Functions("fixture")
	actual := fns["actual"]
	if len(fns) != 2 || fns["empty"].Embedded != nil || actual.ReturnType != "Str" || actual.Embedded == nil || !strings.Contains(actual.Embedded.Text, `"---->"`) {
		t.Fatalf("embedded Axon boundary or callable projection lost: %#v", fns)
	}
	if len(d.StructuralErrors(true)) != 0 {
		t.Fatalf("opaque values leaked into brace validation: %#v", d.StructuralErrors(true))
	}
}

func TestDocumentRecoversAtClosingAncestor(t *testing.T) {
	d := ParseDocument("Broken: Dict {\n  nested: Dict <doc:\"unfinished\"\n}\nNext: Dict { value: Str }\n")
	if len(d.Members) != 2 || d.Text(d.Members[1].Name) != "Next" || d.Members[0].Body < 0 || !d.Blocks[d.Members[0].Body].Closed {
		t.Fatalf("lost declaration after damaged metadata: %#v", d.Members)
	}
}

func TestDocumentRetainsDataAndMarkerSpelling(t *testing.T) {
	d := ParseDocument(`@air-flow: ph.points::AirFlowSp {
  unit: Unit "cfm"
  target: @site::ahu-1
  value: -12.5kW
}
Points: Dict {
  *air <doc:"A global marker">
  readings: List<of: Points.air>
}`)
	if len(d.Members) != 2 || !d.Members[0].Instance || d.Text(d.Members[0].Name) != "air-flow" || len(d.Nominal("fixture").Types) != 1 {
		t.Fatalf("instance did not stay distinct from specs: %#v", d.Members)
	}
	instance := d.Blocks[d.Members[0].Body].Members
	if len(instance) != 3 || d.Text(instance[1].Value) != "@site::ahu-1" || d.Text(instance[2].Value) != "-12.5kW" {
		t.Fatalf("lost scalar spelling: %#v", instance)
	}
	fields := d.Blocks[d.Members[1].Body].Members
	if len(fields) != 2 || !fields[0].Marker || !fields[0].Global || len(fields[0].Metadata) != 1 {
		t.Fatalf("global marker lost its metadata: %#v", fields)
	}
	idx := d.BlockAt(7, 22)
	if idx < 0 || d.Blocks[idx].Open != "<" {
		t.Fatalf("metadata cursor is not inside a metadata block: %d", idx)
	}
	of := d.Blocks[idx].Members[0]
	if d.Text(of.Type.Operands[0]) != "Points.air" {
		t.Fatalf("dotted type path lost: %#v", of)
	}
}
