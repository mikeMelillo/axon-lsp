# Axon LSP Roadmap

## Version 0.6.x - Current Direction

This is the product-level roadmap. Detailed implementation proposals and their
review status live in the [planning index](docs/plans/README.md); implemented
behavior and known limitations are documented in the
[analysis and type reference](docs/type-intelligence.md).

### Completed

- Go-based language server bundled directly in the VSIX
- No external Python runtime requirement
- Basic autocomplete for Axon functions
- Hover information
- Go to definition with local/core/external support
- Diagnostics for undefined functions
- Support for `defcomp` syntax
- Basic syntax highlighting
- Function signature help
- Reference finder
- Document symbols, multi-root indexing, and configurable external sources
- Xetolib archive indexing and read-only source navigation
- Current-file and editable-source precedence over archived metadata
- Optional bundled Xeto metadata, with legacy defs retained
- Dot-call receiver validation and explicit Xeto parameter-default metadata
- Source-spanned trap (`->`) expressions, tag-path handling, and mixed call/index chains
- Position-aware definition/reassignment diagnostics and conservative mutation typing
- Declared nominal ancestry for embedded Xeto hints and conservative argument checks,
  with a pinned qualified type catalog (structural fitting remains deferred)
- Function-value typing for named/inline callbacks, distinct from invocation returns
- Structured signature parameter/default labels and lexical call-target guards,
  including isolated multiline Trio source records

### Direction

- Make parsing, recovery, source mapping, and name resolution more consistent
  across editor features before adding broader diagnostics.
- Add useful type inference incrementally, preserving unknown results where
  runtime behavior or metadata is incomplete.
- Extend Xeto support with qualified spec/slot modeling, offline library/version
  contexts, and carefully bounded structural conformance.
- Continue legacy workflows and catalog coverage while supporting the 4.x shift
  away from `defcomp`.
- Explore snippets, optional code-quality checks, and preservation-safe formatting
  after the analysis foundation is dependable.

The planning index owns priorities and the deferred backlog; its detailed plans
own delivery sequences and acceptance criteria. Proposals are not release
commitments.

## Recent Notes

- 0.6.1: Axon Review exposes static diagnostics and Xeto resolution over MCP
  in trusted VS Code workspaces and standalone clients. See the
  [changelog](CHANGELOG.md) and [release guide](docs/releasing.md).

- 0.6.0: index source locations and docs for named specs and
  `+Funcs` members; add host type completion, qualified symbol search, navigation,
  highlighting, and linked duplicate diagnostics within selected library copies.
  Inherited slot navigation, desktop highlighting, semantic tokens, typed
  `.xetod` editing and props-based discovery are implemented. Version solving
  remains separate.

- 0.5.1
    - Treat `m` and `na` as ordinary Axon identifiers rather than marker literals, retaining callback scope in the QName-migration example and parenthesized/unparenthesized lambda headers

- 0.5.0
    - Make workspace functions consistently outrank external/archive and bundled definitions across lookup, completion, hover, signature help, and diagnostics; keep workspace Xeto functions available in every metadata mode
    - Preserve lambda parameter scope when a body starts after a newline following `=>`, including returned dictionaries and nested callbacks in the full hypothesis/grid examples
    - Offer context-aware Func scaffold ghost-text previews for direct +Funcs members, with explicit acceptance, snippet tab stops, a disable setting, and command/completion fallbacks; no automatic insertion
    - Add host-Xeto brace diagnostics: unexpected closing braces while editing and unmatched opening braces on save, with declaration anchors where identifiable
    - Ignore quoted/comment/embedded metadata content and preserve valid bodyless signatures; full grammar validation and formatting remain deferred

- 0.4.5
    - Recover the pinned native `parseUri` checked default and test incomplete-edit/restoration cycles for recursive and conditional bindings in Xeto and Trio
    - Resolve local recursive lambda bindings inside their own bodies and nested callbacks without hoisting other declarations or borrowing same-named global signatures
    - Preserve grouped `if` branches and multiline `else if` initializers such as `association`; handle wrapped binary operands and comma-separated dictionary entries in the full classifier-result regression
    - Parse marker/removal dictionaries such as `{flag}` and `{-limit}` inside parameter defaults, retaining required parameter bindings in the full infeed pipeline regression
    - Parse explicit Xeto scalar defaults (`Bool "true"` and `<val:"true">`) separately from parameter types
    - Supplement reviewed older bundled signatures with revision-verified native defaults and generated provenance; preserve required arguments, nullability, and workspace overrides
    - Limit Trio diagnostics and diagnostic-produced references to isolated `src:` bodies; treat `ruleOn`, help text, and other record fields as data while preserving host positions and real body errors
    - Recognize mixed required/defaulted lambda parameters in Trio diagnostics; share signature parsing with the Axon AST so required inputs remain scoped and nested defaults do not create phantom parameter names
- 0.4.4
    - Retain `List` facts for literal-backed captured accumulators such as `results: []; recs.each(r => results = results.add(...))` when every write preserves List; share the fact across diagnostics and Xeto hover/completion without executing callbacks
    - Preserve declarations following an `if` without `else`; fix the full `firstPassPipeline` reproduction losing `results: []` after its preceding conditional, with empty/populated List and live-edit hover regressions
    - Preserve bindings initialized by chained lambdas containing `try do ... end catch ...`; try/catch no longer consumes the enclosing lambda's `end`
    - Keep leading-dot multiline method chains attached to their receivers, preventing `.map(...)` callbacks from being mistaken for the List argument
    - Show the `Func` type in known-function tooltips across host formats while retaining signatures and return types
    - Recognize named functions, inline lambdas, and initializer aliases as `Func` values without confusing them with invocation return types
    - Improve callback completion and hover while respecting lexical shadowing and conservative reassignment invalidation
    - Build signature parameters from structured type/default metadata, with a quote/nesting-aware legacy fallback so commas inside defaults do not create phantom parameters
    - Prevent local callbacks, parameters, and aliases from borrowing unrelated global signatures; retain unknown local signatures rather than guessing
    - Use containing Trio source records for multiline signature help, preserving inline `src:` columns and isolating bindings between records
    - Add focused regressions and update READMEs, plans, and documented callback/type-inference limitations
    - Automated tests, race checks, vet, client checks, cache verification, and all six server builds passed; manual VS Code smoke testing pending
- 0.4.3
    - Add trap-operator AST support and tag-safe hover, definition, and reference lookup
    - Separate variable definitions from reassignment with position-aware lexical binding resolution
    - Preserve signature help around trap arguments and recover following statements after incomplete input
    - Consolidate overlapping diagnostic tests and refresh documentation
    - Automated checks and user-reported manual VS Code smoke testing passed
- 0.2.x
    - Replace the Python server with a bundled Go server
    - Cross-compile extension binaries for the 6 supported desktop targets
    - Replace cache generation with a Go builder
- 0.1.8
    - Inline object detection for function-definition false positives
    - Function signature support added
    - Exclude detection within `doc` and `summary` tags
    - Reference finder support added
- 0.1.5 - 0.1.7
    - Add `//lspignore` for single-line omissions
    - Correct local Fantom function indexing
    - Omit `Text(args)` patterns inside strings correctly
    - Add detection for local helper functions
