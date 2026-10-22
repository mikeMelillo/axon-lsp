package lsp

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
)

func TestXetoStructuralDiagnosticLifecycle(t *testing.T) {
	s := NewServer(bytes.NewReader(nil), &bytes.Buffer{})
	m, err := index.NewManager()
	if err != nil {
		t.Fatal(err)
	}
	s.manager = m
	const uri = "file:///workspace/structure.xeto"
	for _, test := range []struct {
		source string
		saved  bool
		count  int
	}{
		{"+Funcs {\n f: Func {", false, 0},
		{"+Funcs {\n f: Func {", true, 2},
		{"+Funcs {\n f: Func {}\n}", false, 0},
		{"+Funcs {}\n}", false, 1},
		{"+Funcs {}", false, 0},
	} {
		s.setDocument(uri, test.source)
		s.writer = &bytes.Buffer{}
		if err := s.publishDiagnostics(uri, test.saved); err != nil {
			t.Fatal(err)
		}
		reader := NewServer(bytes.NewReader(s.writer.(*bytes.Buffer).Bytes()), &bytes.Buffer{})
		payload, err := reader.readMessage()
		if err != nil {
			t.Fatal(err)
		}
		var notification struct {
			Params publishDiagnosticsParams `json:"params"`
		}
		if err := json.Unmarshal(payload, &notification); err != nil {
			t.Fatal(err)
		}
		if len(notification.Params.Diagnostics) != test.count {
			t.Fatalf("unexpected diagnostics: %s", payload)
		}
		for _, d := range notification.Params.Diagnostics {
			if d.Severity != 1 {
				t.Fatal("structural errors must be red", d)
			}
		}
	}
}
