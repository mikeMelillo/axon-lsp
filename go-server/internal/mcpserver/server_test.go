package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/review"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReviewToolsCheckSavedDraftAndRefreshedWorkspace(t *testing.T) {
	root := t.TempDir()
	dependency := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "xeto.props"), "path="+dependency)
	write(filepath.Join(dependency, "src/xeto/plant/lib.xeto"), "pragma: Lib")
	write(filepath.Join(dependency, "src/xeto/plant/types.xeto"), "Panel: Dict")
	write(filepath.Join(root, "controls/lib.xeto"), `pragma: Lib <depends: {{lib:"plant"}}>`)
	const saved = "+Funcs {\n  savedReviewFn: Func { returns: Str }\n}"
	const draft = "+Funcs {\n  draftReviewFn: Func { returns: Str }\n  otherReviewFn: Func {\n    <axon:---\n    draftReviewFn()\n    undefinedReviewFn()\n    --->\n  }\n}"
	target := filepath.Join(root, "controls/funcs.xeto")
	write(target, saved)
	write(filepath.Join(root, "consumer.axon"), "draftReviewFn()")
	write(filepath.Join(root, "consumer.trio"), "name: client\nfunc\nsrc:\n  () => savedReviewFn()")

	workspace, err := review.Open(review.Config{Workspace: root, WarnMissingArguments: true})
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	server := New(workspace, "test")
	ctx := t.Context()
	left, right := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, left, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, right, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("unexpected tool discovery: %#v, %v", tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("tool is not described as read-only: %#v", tool)
		}
	}
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	decode := func(response *mcp.CallToolResult, target any) {
		t.Helper()
		if response.IsError {
			t.Fatalf("unexpected tool error: %#v", response.Content)
		}
		data, err := json.Marshal(response.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, target); err != nil {
			t.Fatal(err)
		}
	}
	check := func(args map[string]any) review.Result {
		t.Helper()
		var result review.Result
		decode(call("check_axon", args), &result)
		return result
	}
	if result := check(map[string]any{"path": "consumer.trio"}); result.Draft || result.Diagnostics == nil || len(result.Diagnostics) != 0 {
		t.Fatalf("unexpected saved check: %#v", result)
	}
	result := check(map[string]any{"path": "controls/funcs.xeto", "source": draft})
	if !result.Draft || len(result.Diagnostics) != 1 || result.Diagnostics[0].Range.Start.Line != 5 ||
		!strings.Contains(result.Diagnostics[0].Message, "undefinedReviewFn") {
		t.Fatalf("draft or host mapping failed: %#v", result)
	}
	if bytes, err := os.ReadFile(target); err != nil || string(bytes) != saved {
		t.Fatalf("draft changed saved file: %q, %v", bytes, err)
	}
	if result := check(map[string]any{"path": "consumer.axon"}); len(result.Diagnostics) != 1 ||
		!strings.Contains(result.Diagnostics[0].Message, "draftReviewFn") {
		t.Fatalf("draft leaked into the next request: %#v", result.Diagnostics)
	}
	if result := check(map[string]any{"path": "consumer.trio"}); len(result.Diagnostics) != 0 {
		t.Fatalf("saved function was not restored: %#v", result.Diagnostics)
	}
	write(target, draft)
	if result := check(map[string]any{"path": "consumer.axon"}); len(result.Diagnostics) != 0 {
		t.Fatalf("on-disk changes did not refresh the index: %#v", result.Diagnostics)
	}
	var resolution review.Resolution
	decode(call("explain_resolution", map[string]any{"path": "controls/funcs.xeto"}), &resolution)
	if resolution.Library != "controls" || len(resolution.Candidates) != 1 ||
		resolution.PropsRoots[filepath.Join(dependency, "src/xeto")] != filepath.Join(root, "xeto.props") {
		t.Fatalf("wrong workspace context: %#v", resolution)
	}
	if response := call("check_axon", map[string]any{"path": "../escape.axon", "source": "1"}); !response.IsError {
		t.Fatal("parent traversal must be rejected")
	}
	if result := check(map[string]any{"path": "new.axon", "source": ""}); !result.Draft || len(result.Diagnostics) != 0 {
		t.Fatalf("empty draft should not read a saved file: %#v", result)
	}
}
