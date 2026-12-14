package mcpserver

import (
	"context"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/review"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checkInput struct {
	Path   string  `json:"path" jsonschema:"Workspace-relative path to an .axon, .trio, .xeto, or .xetod file. It can be a new path when source is supplied."`
	Source *string `json:"source,omitempty" jsonschema:"Optional complete draft text. Omit to check the current saved file. Drafts are never written to disk."`
}

type resolutionInput struct {
	Path string `json:"path" jsonschema:"Workspace-relative source path whose project and library context should be explained."`
}

func New(workspace *review.Workspace, version string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "axon-lsp", Version: version}, &mcp.ServerOptions{
		Instructions: "Use check_axon for static review of saved files or drafts. A clean result does not prove runtime correctness. Use explain_resolution to inspect the library context behind a check. Neither tool writes files or evaluates Axon.",
	})
	closedWorld := false
	mcp.AddTool(server, &mcp.Tool{
		Name: "check_axon",
		Description: "Return static diagnostics for a saved Axon, Trio, Xeto, or Xeto data file, or for a complete unsaved draft at that path. " +
			"Positions are zero-based LSP lines and UTF-16 columns; severity 1 is an error and 2 is a warning.",
		Annotations: &mcp.ToolAnnotations{Title: "Check Axon source", ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input checkInput) (*mcp.CallToolResult, review.Result, error) {
		result, err := workspace.Check(ctx, input.Path, input.Source)
		return nil, result, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "explain_resolution",
		Description: "Show search roots, props files, and the selected Xeto library copy for a source path.",
		Annotations: &mcp.ToolAnnotations{Title: "Explain Xeto library resolution", ReadOnlyHint: true, OpenWorldHint: &closedWorld},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input resolutionInput) (*mcp.CallToolResult, review.Resolution, error) {
		result, err := workspace.Resolve(ctx, input.Path)
		return nil, result, err
	})
	return server
}
