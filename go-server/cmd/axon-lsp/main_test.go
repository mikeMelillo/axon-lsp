package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLanguageServerLaunch(t *testing.T) {
	if os.Getenv("AXON_LSP_TEST_LAUNCH") == "1" {
		for i, arg := range os.Args {
			if arg == "--" {
				os.Args = append([]string{os.Args[0]}, os.Args[i+1:]...)
				main()
				return
			}
		}
		t.Fatal("missing test argument separator")
	}

	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "default"},
		{name: "vscode", args: []string{"--stdio"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"-test.run=^TestLanguageServerLaunch$", "--"}, tc.args...)
			cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
			cmd.Env = append(os.Environ(), "AXON_LSP_TEST_LAUNCH=1")
			cmd.Stdin = strings.NewReader(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(initialize), initialize))
			output, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(output, []byte(`"capabilities"`)) {
				t.Fatalf("language server failed to initialize: %v\n%s", err, output)
			}
		})
	}
}
