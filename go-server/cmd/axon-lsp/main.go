package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/lsp"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/mcpserver"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/review"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	// vscode-languageclient appends --stdio when launching the editor server.
	if len(os.Args) > 1 && !(len(os.Args) == 2 && os.Args[1] == "--stdio") {
		switch os.Args[1] {
		case "mcp":
			if err := runMCP(os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
				log.Fatal(err)
			}
		case "--help", "-h", "help":
			fmt.Fprintln(os.Stderr, "Usage: axon-lsp [--stdio | mcp --workspace PATH]\nWith no arguments, starts the language server on stdio.")
		default:
			log.Fatalf("unknown command %q; use --help", os.Args[1])
		}
		return
	}
	server := lsp.NewServer(os.Stdin, os.Stdout)
	if err := server.Run(); err != nil {
		log.Fatal(err)
	}
}

func runMCP(args []string) error {
	var config review.Config
	var mode string
	flags := flag.NewFlagSet("axon-lsp mcp", flag.ContinueOnError)
	flags.StringVar(&config.Workspace, "workspace", "", "workspace directory for tool paths (required)")
	flags.StringVar(&mode, "mode", string(index.ModeAuto), "bundled function metadata: auto, defs, or specs")
	flags.BoolVar(&config.IgnoreBundledXeto, "ignore-bundled-xeto-cache", false, "ignore bundled Xeto libraries")
	flags.BoolVar(&config.WarnMissingArguments, "warn-missing-arguments", true, "warn when required Axon arguments are missing")
	flags.Func("external-path", "additional library path (repeat in precedence order)", func(path string) error {
		if path == "" {
			return errors.New("external path must not be empty")
		}
		config.ExternalPaths = append(config.ExternalPaths, path)
		return nil
	})
	flags.Func("include-workspace", "other workspace root to index (repeat as needed)", func(path string) error {
		if path == "" {
			return errors.New("workspace root must not be empty")
		}
		config.AdditionalWorkspaces = append(config.AdditionalWorkspaces, path)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	config.Mode = index.Mode(mode)
	switch config.Mode {
	case index.ModeAuto, index.ModeDefs, index.ModeSpecs:
	default:
		return fmt.Errorf("invalid mode %q", mode)
	}
	workspace, err := review.Open(config)
	if err != nil {
		return err
	}
	defer workspace.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return mcpserver.New(workspace, lsp.Version).Run(ctx, &mcp.StdioTransport{MaxLineLength: 16 << 20})
}
