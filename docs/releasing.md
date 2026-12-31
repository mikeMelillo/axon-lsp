# Building a release

Use Node.js 22+, Go 1.25+, Git and tar. Set the release version with
`npm version <version> --no-git-tag-version` when bumping versions. The npm
build injects `package.json`'s version into both servers; direct Go builds
report `dev`. Finish README edits before packaging: every artifact embeds it.

Prepare the [pinned source checkouts](cache-baseline.md) for `check:cache`.
From the project root:

```sh
npm ci
npm run test:client
npm run test:go
go -C go-server vet ./...
go -C go-server test -race ./...
npm run check:cache
npm run package:all
version=$(node -p "require('./package.json').version")
(cd "build/mcp/$version" && sha256sum -c SHA256SUMS)
```

`vsce package` runs `vscode:prepublish` to compile the client and all six
servers. The standalone archives reuse those binaries. `npm run package`
produces only the VSIX; `npm run package:mcp` regenerates only the archives
and their checksums. Run `package:all` last for a complete manifest.

Install `build/axon-lsp-<version>.vsix` in a clean VS Code profile. Check
completion and diagnostics, then start **Axon Review** from **MCP: List Servers**
in a trusted folder on VS Code 1.101+. Exercise both tools on a sample project.

Upload the tested VSIX to the Marketplace. Tag the matching release commit
`v<version>` and attach the VSIX, six `.tar.gz` archives and `SHA256SUMS` from
`build/mcp/<version>/` to the GitHub release.
