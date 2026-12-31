# Axon LSP — Xeto and Axon development in VS Code

Axon LSP is growing from an Axon language server into a Xeto development
environment for SkySpark and Haxall. In VS Code, you can define specs in
`.xeto`, complete inherited slots in `.xetod` data, and jump from a slot
to its declaration. When a project has several copies of a library, you can
inspect which one the editor selected and how it found it.

Write Xeto function bodies or Trio `src:` records. Completion, signature help,
navigation, and diagnostics draw on your workspace, external libraries,
Fantom `@Axon` definitions, and bundled metadata.

The extension includes the Go server for Linux, macOS, and Windows.

## What's new in v0.6.1

- **Axon Review** brings two read-only tools to Model Context Protocol (MCP)
  clients. Use `check_axon` to review a saved file or draft and
  `explain_resolution` to inspect the Xeto libraries behind that review.
- **Two ways to connect:** start Axon Review from the extension in a trusted
  VS Code 1.101+ workspace, or download a standalone server for Linux, macOS,
  or Windows on x64 or arm64.
- **Consistent version reporting:** the packaged language server and MCP
  server both report the extension version.

See the [changelog](CHANGELOG.md) for earlier changes, including the Xeto
editing features introduced in 0.6.0. The [analysis and type reference](docs/type-intelligence.md)
describes the limits of static analysis.

## Features

- **Autocomplete**: Intelligent code completion for Axon functions
- **Hover Information**: View function documentation on hover
- **Go to Definition**: Navigate to local definitions and known core/external function sources
- **Signature Help**: See function arguments while typing
- **References**: Find function usages in the workspace
- **Diagnostics**: Undefined functions, unresolved receivers and simple arguments, undefined reassignment targets, missing arguments, and definite argument-type mismatches
- **Xeto editing**: Complete specs and inherited slots, navigate typed `.xetod` instances, and scaffold `+Funcs` members
- **Library discovery**: Inspect `xeto.props` and `fan.props` search paths and navigate read-only `.xetolib` sources
- **Block Navigation**: Highlight and fold matching `do`/`end`, `defcomp`/`end`, `if`/`else`, and `try`/`catch` pairs
- **Document Structure**: Function ranges support Outline, Breadcrumbs, and VS Code Sticky Scroll

## Installation

### From Marketplace (recommended)

[Marketplace Install](https://marketplace.visualstudio.com/items?itemName=mikeMelillo.axon-lsp)

### From Source

```bash
# Install dependencies
npm install

# Optional: refresh bundled core cache
npm run build:cache

# Package the extension
npm run package

# Install the .vsix file
code --install-extension build/axon-lsp-<version>.vsix
```

## Requirements

- VS Code 1.80+

The language server is bundled as a platform-specific Go binary inside the extension for:

- Linux x64 / arm64
- macOS x64 / arm64
- Windows x64 / arm64

## Use Axon Review in an MCP client

Both setups provide the same two tools. They read project sources locally
without executing Axon or writing files. A clean check cannot guarantee
runtime correctness.

### VS Code extension

In VS Code 1.101 or later, open a trusted folder and look for **Axon Review**
under **MCP: List Servers**. The extension registers its bundled executable
automatically; no `mcp.json` is needed. Enable or start the server when prompted
by VS Code. The first workspace folder is used by default;
`axonLsp.indexAllWorkspaceFolders` exposes a server for each selected folder.

### Standalone binary

Download the `axon-lsp-<version>-mcp-<platform>-<arch>.tar.gz` archive for
your machine from [GitHub Releases](https://github.com/mikeMelillo/axon-lsp/releases).
Extract it and point your MCP client at the executable in `bin/`. You can
run it without VS Code or Go. For a client that uses an `mcpServers` object,
here is a Linux x64 example using local stdio:

```json
{
  "mcpServers": {
    "axon-review": {
      "command": "/path/to/extracted/bin/axon-lsp-linux-x64",
      "args": ["mcp", "--workspace", "/absolute/path/to/project"]
    }
  }
}
```

The server reads project `xeto.props` / `fan.props` and supports repeatable
`--external-path` arguments for explicit libraries. Run the extracted binary
with `mcp --help` for all options.

### `check_axon` — review a saved file or draft

Pass a workspace-relative `path` ending in `.axon`, `.trio`, `.xeto`, or
`.xetod`. To check the file on disk, send only the path:

```json
{ "path": "src/xeto/controls/funcs.xeto" }
```

To check unsaved changes or a proposed new file, include the **complete**
file text in `source`. The tool uses that draft for this call only. Saved
files and drafts each have a 2 MiB limit.

```json
{ "path": "examples/check.axon", "source": "missingDemoFunction()" }
```

The result includes `path`, a `draft` flag, and `diagnostics`. If the project
has no definition for `missingDemoFunction`, the example reports an undefined
function. Each diagnostic includes a message, severity (`1` for error, `2`
for warning), and a range with zero-based lines and UTF-16 columns.

### `explain_resolution` — find the selected Xeto library

If a check reports an unexpected signature or the editor jumps to a different
copy of a spec, pass the same workspace-relative `path` to `explain_resolution`:

```json
{ "path": "src/xeto/controls/funcs.xeto" }
```

The result shows workspace and external search roots, the props files the
server found, and the roots those files contributed. When the file belongs
to a known Xeto library, it also identifies the selected copy. Compare that
location with your checkout before changing the code to match a diagnostic.

To build from source, use Node.js 22+ and Go 1.25+. `npm run package:mcp`
creates the six standalone archives and checksums. `npm run package:all`
includes the VSIX in the same release directory. See the [release guide](docs/releasing.md).

## Configuration

The extension works out of the box with its bundled function cache and workspace scanning.

Available settings:

- `axonLsp.externalPaths`: additional source directories outside the workspace, including Haxall installations or source checkouts
- `axonLsp.mode`: function-metadata preference (`auto`, `defs`, or `specs`; default: `auto`)
- `axonLsp.indexAllWorkspaceFolders`: index every folder in a multi-root VS Code workspace as local Axon sources
- `axonLsp.ignoreBundledXetoCache`: ignore bundled Xeto function/nominal type metadata while retaining workspace, external-path, and archive sources, plus the legacy defs cache and intrinsic primitive checks (default: `false`)
- `axonLsp.warnMissingArguments`: warn about omitted required arguments (default: `true`); explicit Xeto parameter defaults permit omission without changing the declared nullability

Notes:

- Configured external paths are indexed recursively up to 4 directory levels below each root for `.trio`, `.axon`, `.fan`, `.xeto`, and `.xetolib` sources.
- `axonLsp.externalPaths` can point at a Haxall-style clone root; source folders must fall within that depth budget.
- `axonLsp.haxallPaths` has been removed. Move its entries into `axonLsp.externalPaths` and remove the old setting. To preserve previous precedence, place the former Haxall paths before other external paths.
- Multi-root indexing is disabled by default, so only the first VS Code workspace folder is scanned. Enabling it may increase startup time and memory usage for large workspaces.
- If the same function exists in multiple places, requests prefer the current editable workspace file, then other workspace editable sources, then workspace archives, then external sources, then the bundled core cache. Viewing an external file or archive never promotes it over workspace definitions. Selected workspace folders form one index; there is no separate local/global workspace tier.
- Within the workspace, editable sources take precedence over `.xetolib` entries. The same rule applies within each external root. Unsaved edits update lookup, completions, hover, signature help, definitions, and diagnostics for open documents; closing a buffer restores its disk content or falls back to the remaining sources.
- Indexed workspace functions remain available in every metadata mode, including `defs`. Modes still select bundled fallbacks and break source-model ties. Lookup and completion use the same winner and its entire contract; absent workspace defaults, return types, or documentation are not filled from lower-priority sources. Lexical parameters and local bindings still shadow indexed functions.
- Within `axonLsp.externalPaths`, earlier paths take precedence when functions have the same name. These paths do not control the bundled cache.
- Enable `axonLsp.ignoreBundledXetoCache` to exclude bundled Xeto metadata from function lookup, nominal ancestry, completions, hover, signature help, definitions, and diagnostic resolution in every mode. Changes apply without restarting the server and refresh diagnostics for open documents. Legacy bundled defs and intrinsic primitive checks remain available; this is not a workspace-only setting and does not remove bundled assets from the extension.
- Enable VS Code's `editor.stickyScroll.enabled` setting to keep the current function declaration visible while scrolling through long bodies.

### Xetolib Archives

Workspace and external-path scans read `.xetolib` ZIP archives containing normal Xeto source trees, such as `example.lib/lib.xeto` and `example.lib/specs.xeto`. Each `.xeto` entry is indexed using the existing Xeto parser for callable functions and spec names; archives are read in memory without extracting files.

- Go to Definition opens archive entries as read-only virtual source documents.
- Archive replacement and deletion refresh the index and invalidate stale entries. Changes are watched in both workspace and configured external directories.
- Build-output directory creation/removal triggers debounced reconciliation, including configured roots that do not exist yet. Archive updates refresh caller diagnostics and use bounded recovery retries for files observed mid-write. VS Code watcher exclusions or writes completing after the retry window can still require another event or a window reload.
- Archives are read-only library sources. Editable `.xetod` instances also receive host brace diagnostics.

### Xeto data, highlighting, and library discovery

Open a `.xetod` instance such as `ph.points::DuctAirFlowSp { }` to complete
its declared and inherited slots. Hover or jump from a key to its declaring
spec, including in nested typed dicts. Unqualified types use the nearest
indexed `lib.xeto`; enum slots offer their declared values. The document
outline and folding describe the instance without adding it to workspace
symbol search.

The desktop extension searches ancestors of the active source and selected
workspace roots for `xeto.props`, then `fan.props`. The first `path=` line
lists semicolon-separated paths relative to that file. The containing project
and each listed project contribute `src/xeto` and `lib/xeto` in that order.
Workspace sources and explicitly configured `axonLsp.externalPaths` keep
priority over these discovered dependencies; bundled libraries are the fallback.
Creating, editing, or deleting a props file refreshes discovery.

Click **Xeto: …** beside the language mode, or run **Xeto: Show Library
Resolution**, to see the active file's owning library, ordered search roots,
and selected library copy. In an archive view, the report shows both the
archive source and the copy used for navigation while retaining the project
that supplied the archive.

TextMate highlighting works before the index loads. Xeto specs and data files
share host syntax, while Axon heredocs and Trio `src:` fields reuse the standalone
Axon grammar. In Trio records, `name`, `navName`, and `dis` values use the
function-name color; other tag values use docstring highlighting. JavaScript,
Python, and Markdown heredocs delegate to their VS
Code grammars. Semantic highlighting adds resolved types, functions, properties,
and bracketed type references in documentation on themes that enable it.

- Library selection follows source-root precedence. The server does not solve dependency version constraints.
- Invalid archives are skipped. Each archive is limited to 128 MiB compressed input, 4,096 entries, 4 MiB of central-directory metadata, 8 MiB per decompressed entry, and 64 MiB total decompressed content. Unsafe entry paths and duplicate paths are rejected; non-Xeto resources also count toward these limits. ZIP64, multi-disk archives, and nonstandard layouts requiring ZIP offset recovery are unsupported.

### Diagnostic Semantics

Both `value.func()` and `value.func` are checked as dot calls, with the receiver bound to the first parameter. Undefined receivers are reported even when a function lacks signature metadata; declared values with unknown types are not treated as undefined.

Axon operators have distinct roles:

```axon
rec: readById(@example)       // : defines a variable
rec = readById(@replacement) // = reassigns an existing variable
rec->siteRef->dis            // -> looks up literal tag names (trap)
rec->curVal.toStr            // . calls a function with an implicit receiver
```

Trap expressions support chaining, calls, and indexing. An unresolved Axon receiver is reported, but tag names are not variables or function references. Filter paths such as `readAll(siteRef->dis == "HQ")` retain their tag-path meaning. Trap-result types remain unknown; the server does not resolve referenced records or check whether a runtime tag exists.

Reassignment does not define a variable. Definitions and assignments are resolved in source order within lexical function scopes, including same-line statements. Parameters and captured outer bindings may be reassigned; inner definitions do not escape their function. After reassignment, inferred value types are generally unknown rather than copied from an outdated initializer.

A bounded exception preserves literal-backed List accumulators when every write
to the same lexical binding also produces a List:

```axon
results: []
recs.each(r => results = results.add(r.processRec()))
// results remains List, including inside the callback
```

Axon lists are immutable: built-in `add` returns a new List, so `=` is necessary.
The List fact is shared by Trio/Xeto argument checks and embedded Xeto hover and
completion. Unknown/type-changing writes, shadowed/custom `add` functions, and
over-budget proofs remain conservative. This does not infer list element types,
execute callbacks, or implement general flow-sensitive reassignment inference.

An `if` without `else` preserves the following statement boundary, including
blank lines. A declaration such as `results: []` after
`if(inputSpecs.isNull) inputSpecs = specs()` is retained rather than dropped
during parser recovery. Empty and populated List literals are both supported.

Parenthesized `if` conditions are kept separate from grouped true branches,
including `association: if(ready) (if(mixed) "mixed" else "linked") else "none"`.
Multiline `else if` initializers retain their binding for subsequent statements;
conditions may wrap after `and`/`or`, and dictionary entries may wrap after commas.

Xeto parameter types and defaults are indexed separately. For example, `opts: Dict? <axon:"null">` accepts explicit `null` and may be omitted, while `opts: Dict <axon:"null">` has an omission default but is not inferred to accept explicit `null`. Defaults are preserved as Axon source, not evaluated. Nullable parameters without explicit defaults retain the existing omission behavior. Date, Time, DateTime, and DateSpan literals are distinguished from numbers.

Named functions and inline lambda bindings are recognized as `Func` values when
passed as callbacks. Embedded Xeto callback completion and local hover distinguish
the function itself (`jevCallback`) from its invocation's return type
(`jevCallback(code, headers, body)`). This is nominal callable typing, not callback
signature/arity validation.

Local lambda declarations support self-recursion, including calls inside nested
callbacks: `visit: folder => do ... visit(child) ... end`. Grouped lambda
initializers work too. This does not hoist later declarations, enable ordinary
value self-references, or infer recursive return types.

Required and defaulted lambda parameters can be mixed, for example
`(location, rowNumLow: 3, rowNumHigh: 19) => ...`. All are scoped parameters,
including in Trio `src:` bodies. Trio signatures retain default source text while
indexing plain parameter names; defaults are not evaluated or used to infer
parameter types or validate local-callable arity.

Lambda bodies may start on the next line after `=>`, including `return { ... }`,
ordinary expressions, and `do` blocks. Parameters remain scoped through nested
callbacks, including multiline `map` and `each` calls.
Short names such as `m` and `na` are ordinary Axon identifiers, not marker
literals; they work as lambda parameters, locals, and trap receivers.

Dictionary marker/removal defaults such as `(infeed, date, opts: {-limit})`
are supported: `limit` is a literal dictionary key, not a variable, and the
required parameters remain visible throughout the function body.

Trio diagnostics analyze only `src:` bodies (inline or indented), not record
fields such as `ruleOn`, `help`, or `doc`. Each source record has an independent
scope; diagnostics and diagnostic-produced function references retain document
positions. A Trio document without `src:` has no Axon diagnostics.

Leading-dot multiline method chains retain their implicit receivers. Supported
`try/catch` expressions inside block lambdas do not consume the enclosing lambda's
`end`, so an initializer such as `allTags: points.map(...).findAll(...)` remains
defined afterward. Known-function tooltips show `Func` in both Trio and Xeto
(and other index-backed hover paths), retaining the function's return signature.

Signature help keeps dictionary, list, string, and lambda defaults within their
actual parameter labels; commas inside defaults do not add phantom parameters.
For supported Axon in Xeto bodies and Trio `src` records, a local callback,
parameter, or alias does not borrow a same-named global function's signature.
Local callable signatures remain unknown, so the server returns no signature
help rather than guessing. Trio signature help uses the containing source record,
including multiline calls and inline `src:` forms.

Callback return types are not propagated through higher-order calls: for example,
`ioHttp(..., jevCallback)` retains its catalog return type (`Obj?`), not the
callback's `Dict?`. Function bodies are not checked against their declared return
types. Local lambda/alias call results, structural fitting, and scope-aware local
definition/reference navigation remain incomplete; see the
[current analysis reference](docs/type-intelligence.md).

Metadata not preserved by older bundled catalogs remains incomplete until those catalogs are regenerated. Structural Xeto conformance, complete syntax-error reporting, and flow-sensitive variable type inference remain outside the current diagnostic scope. Some recovery and editor paths still use line-oriented scanning.

### Explicit and recovered parameter defaults

Xeto scalar defaults such as `checked: Bool "true"` and
`checked: Bool <val:"true">` are recognized alongside `<axon:"true">` defaults.
They permit omission without making a non-null parameter nullable. Unfamiliar
scalar encodings retain typed Xeto default text for display, never execution.
Only explicit slot defaults count; a scalar type's inherited value does not
make a function argument optional.

For the pinned Haxall 4.0.6 bundle, reviewed source-verified supplements recover
missing defaults for the read family, `col`, `parseNumber`, and `specs`. Thus
`read(site)` is valid, `read()` still needs a filter, and signature help displays
`checked: Bool = true`. Workspace overrides keep their own contracts. The
supplement is intentionally limited, not general Fantom-default inference;
unreviewed/dynamic defaults are not guessed. See the
[cache baseline](docs/cache-baseline.md#native-default-supplement) for provenance.

## How It Works

### Func block authoring

In Xeto, type a fresh direct `+Funcs` member such as `Foo: Func` to see a faded
inline preview of the signature and embedded-Axon scaffold. Accept with the
editor's inline-suggestion command (normally Tab), dismiss with Escape, or keep
typing. Nothing is inserted automatically. After acceptance, Tab moves from parameters
(include the separating comma when adding parameters) to the default `Obj?`
return type, then the body. VS Code snippet indentation follows editor settings.
Disable `axonLsp.funcBlockPreview` to hide previews (VS Code's inline suggestions
must also be enabled to display them);
`Axon: Insert Func Block` and the `Func block` completion remain available.
Previews are limited to the active single cursor and skip existing bodies.

### Xeto spec search, navigation and contracts

Use **Go to Symbol in Workspace** to search by short or qualified name (for
example `AirFlowSp` or `ph.points::AirFlowSp`). Results include ordinary Xeto
specs as classes, callable function specs, and bundled fallbacks. The container
identifies the library: `acme::AirFlowSp` is distinct from `ph.points::AirFlowSp`.
The document outline shows declarations in the actual file.

In `checkFlow: Func { point: ph.points::AirFlowSp, returns: Bool }`, hover over
`AirFlowSp` for its base and docs, or go to its declaration in `air.xeto`. Type
completion is available after a declaration/slot colon, including `ph.points::`.
Unqualified names use the source library, `sys` and declared dependencies.
`ph.points::DuctAirFlowSp` can satisfy this contract by its declared base.

Direct slots appear under their specs in the document outline. On a new line
in a spec body, completion suggests inherited slots with their declared type,
documentation, and declaring spec. Inheritance follows declared bases and
intersections. A nearer override wins over its ancestor, and an unrelated
conflict offers each definition location without guessing a slot type.
Unresolved bases and unions can limit the suggestions.

Inside `<…>`, completion offers documented metadata from `sys::Spec`, or from
`sys::Lib` for the manifest pragma. An open `lib.xeto` warns on literal
dependencies missing from the index. The warning clears when the library is
indexed. Choice values and `Query<of:…>` entries in `.xeto` and `.xetod`
suggest concrete types with a provable declared relationship to the constraint.

For named specs the editor selects a **whole library copy**: editable workspace,
workspace archive, configured external roots in order, then bundled libraries.
A second copy is not a duplicate declaration. Two declarations of the same name
in a selected named library are errors: each name links to the other occurrences,
search shows one row, and definition lookup offers all targets. This includes
named functions in separate `+Funcs` blocks; reopening `+Funcs` itself is valid.
Loose directories without a library manifest do not claim a global namespace.
These features do not require runtime library loading or structural fitting.

### Xeto structural errors (0.5.0)

Outside embedded Axon, unexpected closing `}` braces are reported as errors
while editing. On save, unmatched opening braces are also reported, anchored to
the function name or `+Funcs` when identifiable. Strings, comments, and metadata
(including embedded Axon) are excluded. Bodyless function signatures remain valid.
Brace ownership can be ambiguous after a deletion; diagnostics identify the
unmatched opener, not a guessed insertion point. This is not full Xeto grammar
validation or automatic formatting.

Axon LSP currently sources functions from:

- workspace sources and unsaved edits
- configured external source directories
- `.xetolib` archives within those roots
- bundled legacy defs and Haxall 4.0.6 Xeto metadata, including selected SkySpark/core metadata

The current parser/indexer supports:

- `func` records in `.trio`
- `@Axon` definitions in `.fan`
- `defcomp` functions
- Xeto `Func` signatures, parameter defaults, and embedded Axon bodies
- Source-backed `.xetolib` archives and Xeto spec names (not full structural conformance)

The extension keeps a compact cached backstop rather than shipping the full Haxall source tree, which keeps installs smaller and startup more predictable.

The bundled source baseline also includes Project Haystack's separate Xeto 5.0.0
standard libraries (`sys`, `ph`, and related libraries), their build properties,
and license texts. A generated nominal type/base catalog supports declared
inheritance in embedded Xeto receiver/argument hints and conservative argument
diagnostics; structural field validation remains deferred. Maintainers can
regenerate the pinned baseline with `npm run build:cache` and verify it without
writing files with `npm run check:cache`. See [cache baseline documentation](docs/cache-baseline.md)
and [third-party notices](THIRD_PARTY_NOTICES.md).

## Understanding the Project

Axon is the language this extension analyzes, but it is usually written inside
another file format rather than opened as a standalone `.axon` document. Axon
source commonly appears in `.trio` function records and in embedded bodies in
`.xeto` files. `.fan` files are useful as a source of `@Axon` function
definitions and metadata.

The file types play different roles:

- **Axon** is the expression language: function calls, local variables,
  literals, lambdas, and related expressions.
- **Trio** is a host format for records, including function records whose
  `src` field can contain Axon.
- **Xeto** describes Specs and functions, including parameter and return types;
  a Xeto `Func` can also contain an embedded Axon body.
- **Fantom** source can provide `@Axon` function definitions for indexing.

When Axon is embedded, the server extracts the Axon region, analyzes it, and
maps editor features back to positions in the host document. Syntax coloring
comes from the TextMate grammars in `syntaxes/`; parsing, symbol lookup, and
diagnostics are handled by the Go server.

### Client and Server

The VS Code client is a small TypeScript layer that starts the language server
and connects it to VS Code using the Language Server Protocol (LSP). Most
language behavior lives in the Go server:

```text
VS Code  ⇄  client/src/extension.ts  ⇄  Go language server
                                          ├─ parse and extract source
                                          ├─ index and resolve symbols
                                          └─ answer LSP requests
```

The main developer entry points are:

| Path | Responsibility |
| --- | --- |
| `client/src/extension.ts` | Extension activation, configuration, and server startup |
| `go-server/cmd/axon-lsp/` | Go language-server executable |
| `go-server/internal/lsp/` | LSP request handling and coordination |
| `go-server/internal/axon/` | Axon tokens, expression AST, source spans, and call context |
| `go-server/internal/diag/` | Semantic diagnostics and call-argument validation |
| `go-server/internal/index/` | Function, Spec, definition, and reference indexes |
| `go-server/internal/scope/` | Local-variable and parameter scope analysis |
| `go-server/internal/trio/` | Trio parsing and embedded Axon extraction |
| `go-server/internal/xeto/` | Xeto parsing, function metadata, and embedded Axon extraction |
| `go-server/internal/fantom/` | Fantom `@Axon` source indexing |
| `go-server/internal/cache/` | Loading bundled function metadata |
| `syntaxes/` | TextMate grammars for editor coloring |
| `scripts/` | Build and cache-generation scripts |

### How an Editor Request Is Resolved

For example, when the server analyzes an embedded Axon function in a Xeto
document, the work is roughly:

1. The LSP layer identifies the Xeto function and its embedded Axon body.
2. The Axon lexer and parser produce tokens and source-spanned expressions.
3. Scope analysis distinguishes local bindings from global names.
4. The index supplies known functions, Specs, signatures, and source locations.
5. Diagnostics or editor results are mapped back to the original Xeto
   document.

Trio has a corresponding extraction path for Axon in `src` fields. Function
definitions and metadata may come from the workspace, configured source roots,
or the bundled cache; the configured precedence is described above.

Some existing analysis still uses line-oriented scanning alongside the Axon
AST. The AST is used for structured expression and call analysis, while older
scanning helpers remain in parts of the validation and reference paths. For
feature-specific implementation details, start in `internal/lsp/` and follow
the call into the responsible package.

### Local Debugging

Run the server checks from `go-server/` with `go test ./...` and `go vet ./...`. From the repository root, `npm run test:client` checks watcher behavior and `npm run compile` checks the TypeScript client.

For callback/signature changes, smoke-test both named and inline callbacks in the
development host, defaults containing quoted/nested commas, and a local callback
that shadows an indexed function. The latter should not show the global
signature. Check that an ordinary unshadowed call still highlights the correct
parameter, including a multiline Trio call. These are suggested manual checks,
not a claim that the current working build has been manually validated.

Also check a captured List accumulator (`results: []` followed by
`recs.each(r => results = results.add(...))`): Xeto hover should show `List`
inside the RHS and afterward, and List-compatible completions should remain
promoted. Replacing a write with an unknown value should restore unknown typing.

Press <kbd>F5</kbd>, or pick the `Run Extension` configuration in `.vscode/launch.json`. Its `build-dev` pre-launch task runs two steps in sequence:

| Task | Script | What it does |
| --- | --- | --- |
| `build-server-dev` | `npm run build:server:dev` | Builds **only** the Go binary this machine can run |
| `watch-client` | `npm run watch` | `tsc -watch`; also the default build task, so <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>B</kbd> recompiles as you edit |

`build:server:dev` passes `--host` to `scripts/build-go.mjs`, which skips the five cross-compiled targets you can't run locally. The saving is small once Go's build cache is warm, but the first build after a reboot is where it pays:

| | All 6 targets | Host only |
| --- | --- | --- |
| Warm cache | ~1.1s | ~0.7s |
| Cold cache | ~44s | ~8s |

Keep using `build:server` (all six) for packaging: `build:all`, `package`, and `publish` all depend on it, and the VSIX has to ship a binary for every platform.

The manifest pins this extension to the `workspace` host so its Go server runs beside the workspace (including over SSH). The debug launch opens `test/file.trio` and the extension starts its language client immediately in Development mode, even if the host restores another editor. Outside Development mode, the extension stays lazy: it starts the client when the first Axon, Xeto, or Fantom document is opened. The `Axon Language Server` output channel should therefore appear immediately in the debug host; its `Using server binary:` line should point into this checkout's `bin/` directory.

You can override the binary used at runtime with `AXON_LSP_SERVER_PATH` if you want to point the extension at a custom local build.

#### If your edits seem to do nothing

The Extension Development Host will happily run an **installed** copy of `mikeMelillo.axon-lsp` instead of your working tree — a VSIX you side-loaded, or the published build, since both share the extension ID. The extension still activates and serves requests, so it looks healthy, but it is running a frozen snapshot and none of your edits reach it.

Check the `Axon Language Server` output channel and read the second line:

```text
Axon Extension Activating...
Using server binary: /path/to/axon-lsp/bin/axon-lsp-linux-x64
```

If that path points inside `~/.vscode-server/extensions/` (remote) or `~/.vscode/extensions/` (local), the dev host is not running your code. Disable the installed copy — Extensions view → `axon-lsp` → gear → **Disable** — or uninstall it, then reload the window. Clients that sync extensions can reinstall it, so re-check this if the symptom comes back.

## Roadmap

See [ROADMAP.md](./ROADMAP.md) for product direction and the [planning index](docs/plans/README.md) for implementation proposals.

## License

MIT License - see [LICENSE](./LICENSE) file.

## Note

Earlier versions of this project used a Python `pygls` server as a quick way to get the extension off the ground. The supported runtime is now the bundled Go server.
