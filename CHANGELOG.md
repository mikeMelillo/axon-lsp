# Axon LSP changes

## 0.6.1

- Use **Axon Review** in trusted workspaces on VS Code 1.101+ or connect a
  standalone MCP client over stdio. `check_axon` checks saved files or supplied
  drafts without executing Axon. `explain_resolution` shows the search roots,
  props files and selected Xeto library copy.
- Download standalone archives for Linux, macOS and Windows on x64 and arm64.
  The VSIX includes the same executables.
- Packaged LSP and MCP servers report the extension version.

## 0.6.0

- Navigate Xeto specs, inherited slots and `+Funcs` members. Edit typed `.xetod`
  instances with completions, hover and go to definition.
- Discover libraries from `xeto.props` and `fan.props`. Run **Xeto: Show Library
  Resolution** to inspect search order. Selection follows source precedence;
  dependency version constraints remain unresolved.
- Highlight standalone Axon, Trio records and embedded Axon in Xeto, with
  semantic highlighting for resolved symbols.
