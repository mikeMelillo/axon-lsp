package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/axon"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/cache"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/diag"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/lexer"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/parser"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/resolver"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/scope"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/trio"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

const Version = "0.3.4"

var serverLog = log.New(os.Stderr, "[axon-lsp] ", log.LstdFlags)

type Server struct {
	reader           *bufio.Reader
	writer           io.Writer
	writeMu          sync.Mutex
	documentsMu      sync.RWMutex
	documents        map[string]openDocument
	lastDuplicates   map[string][]index.Diagnostic
	rootPath         string
	workspaceFolders []workspaceFolder
	manager          *index.Manager
	settings         settingsPayload
	shutdown         bool
}

type openDocument struct {
	source string
	xeto   *xeto.Document
}

func NewServer(r io.Reader, w io.Writer) *Server {
	return &Server{
		reader:    bufio.NewReader(r),
		writer:    w,
		documents: map[string]openDocument{},
	}
}

func (s *Server) Run() error {
	for {
		payload, err := s.readMessage()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		var msg requestMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if msg.Method == "" {
			continue
		}
		if err := s.handle(msg); err != nil {
			_ = s.writeResponse(msg.ID, nil, &responseError{Code: -32603, Message: err.Error()})
		}
		if s.shutdown && msg.Method == "exit" {
			return nil
		}
	}
}

func (s *Server) handle(msg requestMessage) error {
	if s.manager != nil && len(msg.ID) > 0 && strings.HasPrefix(msg.Method, "textDocument/") {
		if handled, err := s.dispatchHostRequest(msg); handled {
			return err
		}
	}
	switch msg.Method {
	case "initialize":
		var params initializeParams
		_ = json.Unmarshal(msg.Params, &params)
		s.rootPath = pathFromInitialize(params)
		s.workspaceFolders = append([]workspaceFolder(nil), params.WorkspaceFolders...)
		manager, err := index.NewManager()
		if err != nil {
			return err
		}
		s.manager = manager
		if params.InitializationOptions != nil {
			s.settings = params.InitializationOptions.Settings
		}
		s.manager.SetMode(parseModeSetting(s.settings.Mode))
		s.manager.SetIgnoreBundledXetoCache(s.settings.IgnoreBundledXetoCache)
		return s.writeResponse(msg.ID, initializeResult{
			Capabilities: serverCapabilities{
				SemanticTokensProvider:    map[string]any{"legend": map[string]any{"tokenTypes": []string{"type", "function", "property"}, "tokenModifiers": []string{}}, "full": true},
				TextDocumentSync:          textDocumentSyncOptions{OpenClose: true, Change: 1, Save: saveOptions{IncludeText: false}},
				DefinitionProvider:        true,
				HoverProvider:             true,
				ReferencesProvider:        true,
				CompletionProvider:        completionOptions{ResolveProvider: false, TriggerCharacters: []string{"(", ":", "<"}},
				SignatureHelpProvider:     signatureHelpOptions{TriggerCharacters: []string{"("}},
				DocumentSymbolProvider:    true,
				WorkspaceSymbolProvider:   true,
				CodeActionProvider:        true,
				DocumentHighlightProvider: true,
				FoldingRangeProvider:      true,
				Workspace: workspaceCapabilities{WorkspaceFolders: workspaceFolderCapabilities{
					Supported:           true,
					ChangeNotifications: true,
				}},
			},
			ServerInfo: serverInfo{Name: "axon-lsp-go", Version: Version},
		}, nil)
	case "initialized":
		if s.manager != nil {
			s.refreshWorkspaceIndexes()
			if err := s.publishOpenDiagnostics(); err != nil {
				return err
			}
			return s.writeNotification("axonLsp/archiveSourcesChanged", struct{}{})
		}
		return nil
	case "workspace/didChangeConfiguration":
		var params didChangeConfigurationParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		indexAllChanged := s.settings.IndexAllWorkspaceFolders != params.Settings.IndexAllWorkspaceFolders
		s.settings = params.Settings
		if s.manager != nil {
			s.manager.SetMode(parseModeSetting(params.Settings.Mode))
			s.manager.SetIgnoreBundledXetoCache(params.Settings.IgnoreBundledXetoCache)
			if indexAllChanged {
				s.refreshWorkspaceIndexes()
			} else {
				s.manager.SetExtraRoots(scanRootsFromSettings(params.Settings))
				s.reapplyOpenDocuments()
			}
			if err := s.writeNotification("axonLsp/archiveSourcesChanged", struct{}{}); err != nil {
				return err
			}
			if err := s.publishOpenDiagnostics(); err != nil {
				return err
			}
		}
		return nil
	case "workspace/didChangeWorkspaceFolders":
		var params didChangeWorkspaceFoldersParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		s.updateWorkspaceFolders(params.Event)
		if s.manager != nil {
			s.refreshWorkspaceIndexes()
			if err := s.writeNotification("axonLsp/archiveSourcesChanged", struct{}{}); err != nil {
				return err
			}
			return s.publishOpenDiagnostics()
		}
		return nil
	case "workspace/didChangeWatchedFiles":
		var params didChangeWatchedFilesParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		return s.updateWatchedFiles(params.Changes)
	case "axonLsp/reconcileSources":
		var params struct {
			URIs []string `json:"uris"`
		}
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		paths := make([]string, 0, len(params.URIs))
		for _, uri := range params.URIs {
			if strings.HasPrefix(uri, "file://") {
				paths = append(paths, pathFromURI(uri))
			}
		}
		return s.reconcileSources(paths)
	case "axonLsp/resolutionContext":
		var params documentSymbolParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		if s.manager == nil {
			return s.writeResponse(msg.ID, nil, nil)
		}
		return s.writeResponse(msg.ID, s.manager.Resolution(params.TextDocument.URI), nil)
	case "axonLsp/embeddedDocument":
		var params embeddedDocumentParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		if params.URI == cache.EmbeddedCoreURI {
			return s.writeResponse(msg.ID, string(cache.EmbeddedCoreFuncs), nil)
		}
		if content, ok := cache.XetoSource(params.URI); ok {
			return s.writeResponse(msg.ID, content, nil)
		}
		if s.manager != nil {
			if content, ok := s.manager.ArchiveContent(params.URI); ok {
				return s.writeResponse(msg.ID, content, nil)
			}
		}
		return s.writeResponse(msg.ID, nil, &responseError{Code: -32602, Message: "unknown embedded document"})
	case "shutdown":
		s.shutdown = true
		return s.writeResponse(msg.ID, map[string]any{}, nil)
	case "exit":
		return nil
	case "textDocument/didOpen":
		var params didOpenParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		s.setDocument(params.TextDocument.URI, params.TextDocument.Text)
		if s.manager != nil {
			s.manager.UpdateDocument(params.TextDocument.URI, params.TextDocument.Text)
		}
		if strings.HasPrefix(params.TextDocument.URI, "axon-ext:/xetolib/") {
			return s.publishDiagnostics(params.TextDocument.URI)
		}
		return s.publishOpenDiagnostics()
	case "textDocument/didChange":
		var params didChangeParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		if len(params.ContentChanges) > 0 {
			s.setDocument(params.TextDocument.URI, params.ContentChanges[len(params.ContentChanges)-1].Text)
			if s.manager != nil {
				s.manager.UpdateDocument(params.TextDocument.URI, params.ContentChanges[len(params.ContentChanges)-1].Text)
			}
		}
		if strings.HasPrefix(params.TextDocument.URI, "axon-ext:/xetolib/") {
			return nil
		}
		return s.publishOpenDiagnostics()
	case "textDocument/didClose":
		var params didSaveParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		s.documentsMu.Lock()
		delete(s.documents, params.TextDocument.URI)
		s.documentsMu.Unlock()
		if s.manager != nil {
			path := pathFromURI(params.TextDocument.URI)
			if content, err := os.ReadFile(path); err == nil {
				s.manager.UpdateDocument(params.TextDocument.URI, string(content))
			} else {
				s.manager.RemoveDocument(params.TextDocument.URI)
			}
		}
		if strings.HasPrefix(params.TextDocument.URI, "axon-ext:/xetolib/") {
			return nil
		}
		if s.manager != nil && filepath.Base(pathFromURI(params.TextDocument.URI)) == "lib.xeto" {
			uri := params.TextDocument.URI
			// Dependency diagnostics belong to open manifests. Clear them
			// on close; indexed duplicate diagnostics remain published.
			if len(s.manager.DuplicateDiagnostics()[uri]) == 0 {
				if err := s.writeNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: []index.Diagnostic{}}); err != nil {
					return err
				}
			}
		}
		return s.publishOpenDiagnostics()
	case "axonLsp/canScaffoldFunc":
		var params hoverParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		doc, ok := s.document(params.TextDocument.URI)
		if !ok || !strings.HasSuffix(strings.ToLower(params.TextDocument.URI), ".xeto") {
			return s.writeResponse(msg.ID, false, nil)
		}
		lines := strings.Split(doc, "\n")
		if params.Position.Line < 0 || params.Position.Line >= len(lines) {
			return s.writeResponse(msg.ID, false, nil)
		}
		// Only ASCII declaration headers are eligible. Convert the LSP UTF-16
		// cursor using the existing rune encoding rather than byte columns.
		line := lines[params.Position.Line]
		for _, following := range lines[params.Position.Line+1:] {
			following = strings.TrimSpace(following)
			if following == "" {
				continue
			}
			if strings.HasPrefix(following, "{") || strings.HasPrefix(following, "<") {
				return s.writeResponse(msg.ID, false, nil)
			}
			break
		}
		column, units := 0, 0
		for _, r := range line {
			if units >= params.Position.Character {
				break
			}
			column += len(string(r))
			if r > 0xffff {
				units += 2
			} else {
				units++
			}
		}
		if units != params.Position.Character {
			return s.writeResponse(msg.ID, false, nil)
		}
		prefix := strings.Join(lines[:params.Position.Line], "\n")
		if params.Position.Line > 0 {
			prefix += "\n"
		}
		return s.writeResponse(msg.ID, xeto.CanScaffoldFunc(prefix+line[:column], line[column:]), nil)
	case "textDocument/didSave":
		var params didSaveParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		if s.manager != nil {
			if doc, ok := s.document(params.TextDocument.URI); ok {
				s.manager.UpdateDocument(params.TextDocument.URI, doc)
			} else if content, err := os.ReadFile(pathFromURI(params.TextDocument.URI)); err == nil {
				s.manager.UpdateDocument(params.TextDocument.URI, string(content))
			}
		}
		if strings.HasPrefix(params.TextDocument.URI, "axon-ext:/xetolib/") {
			return nil
		}
		if err := s.publishOpenDiagnostics(); err != nil {
			return err
		}
		return s.publishDiagnostics(params.TextDocument.URI, true)
	case "textDocument/completion":
		if s.manager == nil {
			return s.writeResponse(msg.ID, index.CompletionList{IsIncomplete: false, Items: []index.CompletionItem{}}, nil)
		}
		var params completionParams
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			return err
		}
		if _, inComment, ok := s.maskedLineAt(params.TextDocument.URI, params.Position); ok && inComment {
			return s.writeResponse(msg.ID, index.CompletionList{IsIncomplete: false, Items: []index.CompletionItem{}}, nil)
		}
		if strings.HasSuffix(pathFromURI(params.TextDocument.URI), ".xeto") {
			if region, fn, inner, ok := s.embeddedRegionAt(params.TextDocument.URI, params.Position); !ok {
				if syntax := s.xetoDocument(params.TextDocument.URI); syntax != nil {
					if schema, prefix, used, hasColon := syntax.MetadataKey(params.Position.Line, params.Position.Character); schema != "" {
						return s.writeResponse(msg.ID, s.manager.MetadataCompletions(schema, prefix, used, hasColon), nil)
					}
					if syntax.BlockAt(params.Position.Line, params.Position.Character) >= 0 {
						doc := syntax.Host()
						r := dataResolver{manager: s.manager, doc: doc, context: params.TextDocument.URI, slots: map[int]map[string][]typeinfo.SymbolSlot{}, specDoc: true}
						dict, prefix, member := doc.DataCursor(params.Position.Line, params.Position.Character)
						if items, ok := r.constraintCompletions(syntax, params.Position, dict, prefix, member); ok {
							return s.writeResponse(msg.ID, items, nil)
						}
					}
					if prefix, ok := syntax.TypePrefix(params.Position.Line, params.Position.Character); ok {
						return s.writeResponse(msg.ID, s.manager.TypeCompletions(params.TextDocument.URI, prefix), nil)
					}
					if owner, prefix := syntax.SlotPrefix(params.Position.Line, params.Position.Character); owner != "" {
						return s.writeResponse(msg.ID, s.manager.SlotCompletions(params.TextDocument.URI, owner, prefix, params.Position.Line), nil)
					}
				}
				serverLog.Printf("completion xeto miss uri=%s pos=%d:%d", params.TextDocument.URI, params.Position.Line, params.Position.Character)
				return s.writeResponse(msg.ID, index.CompletionList{IsIncomplete: false, Items: []index.CompletionItem{}}, nil)
			} else {
				serverLog.Printf("completion xeto hit uri=%s pos=%d:%d fn=%s region=%d:%d inner=%d:%d", params.TextDocument.URI, params.Position.Line, params.Position.Character, embeddedFuncName(fn), region.region.StartLine, region.region.EndLine, inner.Line, inner.Character)
				completions := s.manager.GetCompletionsForURI(params.TextDocument.URI)
				if expected, ok := s.expectedCompletionType(params.TextDocument.URI, region, inner, fn); ok {
					var variables map[string]typeinfo.Ref
					functionValueRelation := typeinfo.Unknown
					if !expected.receiver {
						variables = s.scopeVariables(params.TextDocument.URI, region, inner, fn)
						nonNullable := expected.typ
						nonNullable.Name = strings.TrimSuffix(strings.TrimSpace(nonNullable.Name), "?")
						if s.manager.TypeRelation(nonNullable, typeinfo.Builtin("Func")) == typeinfo.Compatible {
							functionValueRelation = s.manager.TypeRelation(typeinfo.Builtin("Func"), expected.typ)
						}
					}
					items := completions.Items[:0]
					for _, item := range completions.Items {
						if _, shadowed := variables[item.Label]; shadowed {
							continue // Offer the lexical value below, not the indexed function.
						}
						relation := typeinfo.Unknown
						if symbol, found := s.manager.FindFunctionForURI(item.Label, params.TextDocument.URI); found {
							if expected.receiver && len(symbol.Params) > 0 {
								relation = s.manager.TypeRelation(expected.typ, symbol.TypeRef(symbol.ParamTypes[symbol.Params[0]]))
							} else if !expected.receiver {
								// Callback slots accept the function itself. Other slots
								// retain return-type ranking for potential invocations.
								if functionValueRelation == typeinfo.Compatible {
									relation = functionValueRelation
								} else {
									relation = s.manager.TypeRelation(symbol.TypeRef(symbol.ReturnType), expected.typ)
								}
							}
						}
						if relation == typeinfo.Compatible {
							item.SortText = "0-" + item.Label
						} else {
							item.SortText = "1-" + item.Label
						}
						items = append(items, item)
					}
					completions.Items = items
					if !expected.receiver {
						for name, typ := range variables {
							relation := s.manager.TypeRelation(typ, expected.typ)
							if relation == typeinfo.Incompatible {
								continue
							}
							rank := "1-"
							if relation == typeinfo.Compatible {
								rank = "0-"
							}
							completions.Items = append(completions.Items, index.CompletionItem{Label: name, Kind: 6, SortText: rank + name, Detail: strings.TrimPrefix(typ.Name, "sys::")})
						}
					}
				}
				return s.writeResponse(msg.ID, completions, nil)
			}
		}
		return s.writeResponse(msg.ID, s.manager.GetCompletionsForURI(params.TextDocument.URI), nil)
	case "textDocument/definition":
		return s.handleDefinition(msg)
	case "textDocument/hover":
		return s.handleHover(msg)
	case "textDocument/signatureHelp":
		return s.handleSignatureHelp(msg)
	case "textDocument/references":
		return s.handleReferences(msg)
	case "textDocument/documentHighlight":
		return s.handleDocumentHighlights(msg)
	case "textDocument/foldingRange":
		return s.handleFoldingRanges(msg)
	case "textDocument/documentSymbol":
		return s.handleDocumentSymbols(msg)
	case "workspace/symbol":
		return s.handleWorkspaceSymbols(msg)
	case "textDocument/codeAction":
		return s.handleCodeAction(msg)
	default:
		if len(msg.ID) > 0 {
			return s.writeResponse(msg.ID, nil, &responseError{Code: -32601, Message: "method not found"})
		}
		return nil
	}
}

type completionTypeContext struct {
	typ      typeinfo.Ref
	receiver bool
}

func (s *Server) expectedCompletionType(uri string, region embeddedRegionView, pos index.Position, owner *xeto.ParsedFunction) (completionTypeContext, bool) {
	line, ok := region.innerLine(pos.Line)
	if !ok {
		return completionTypeContext{}, false
	}
	prefix := line[:utf16ByteColumn(line, pos.Character)]
	if dot := strings.LastIndex(prefix, "."); dot >= 0 && dot == len(strings.TrimRight(prefix, " \t"))-1 {
		receiver := strings.TrimSpace(prefix[:dot])
		typ, known := s.embeddedExpressionRef(uri, region, pos, receiver, owner)
		return completionTypeContext{typ: typ, receiver: true}, known
	}
	if name, active, found := callAtPosition(region, pos); found {
		if _, shadowed := embeddedScopeModel(region, owner).ResolveAt(name, pos.Line, pos.Character); shadowed {
			return completionTypeContext{}, false
		}
		symbol, found := s.manager.FindFunctionForURI(name, uri)
		if found && active < len(symbol.Params) {
			return completionTypeContext{typ: symbol.TypeRef(symbol.ParamTypes[symbol.Params[active]])}, true
		}
	}
	return completionTypeContext{}, false
}

func (s *Server) scopeVariables(uri string, region embeddedRegionView, pos index.Position, owner *xeto.ParsedFunction) map[string]typeinfo.Ref {
	variables := map[string]typeinfo.Ref{}
	model := embeddedScopeModel(region, owner)
	for name := range model.NamesAtPosition(pos.Line, pos.Character) {
		typ, _ := s.expressionRef(uri, name, pos, model, owner, 0)
		variables[name] = typ
	}
	return variables
}

func (s *Server) handleCodeAction(msg requestMessage) error {
	var params codeActionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	line, ok := s.lineAt(params.TextDocument.URI, params.Range.Start.Line)
	if !ok {
		return s.writeResponse(msg.ID, []codeAction{}, nil)
	}
	masked, ok := s.maskedSource(params.TextDocument.URI)
	if !ok || masked.IsComment(params.Range.Start.Line, params.Range.Start.Character) || masked.LineCommentContains(params.Range.Start.Line, "//lspignore") {
		return s.writeResponse(msg.ID, []codeAction{}, nil)
	}
	for _, diagnostic := range params.Context.Diagnostics {
		if !strings.HasPrefix(diagnostic.Message, "Undefined function:") {
			continue
		}
		action := codeAction{
			Title: "Ignore this line with //lspignore",
			Kind:  "quickfix",
			Edit: workspaceEdit{Changes: map[string][]textEdit{
				params.TextDocument.URI: {{
					Range: rangeParams{
						Start: index.Position{Line: params.Range.Start.Line, Character: len(line)},
						End:   index.Position{Line: params.Range.Start.Line, Character: len(line)},
					},
					NewText: " //lspignore",
				}},
			}},
		}
		return s.writeResponse(msg.ID, []codeAction{action}, nil)
	}
	return s.writeResponse(msg.ID, []codeAction{}, nil)
}

func scanRootsFromSettings(settings settingsPayload) []index.ScanRoot {
	roots := make([]index.ScanRoot, 0, len(settings.ExternalPaths))
	for _, path := range settings.ExternalPaths {
		roots = append(roots, index.ScanRoot{Path: path, Kind: index.ScanRootExternal})
	}
	return roots
}

func (s *Server) selectedWorkspaceRoots() []index.ScanRoot {
	folders := s.workspaceFolders
	if len(folders) == 0 {
		if s.rootPath == "" {
			return nil
		}
		return []index.ScanRoot{{Path: s.rootPath, Kind: index.ScanRootWorkspace, Label: "workspace"}}
	}
	if !s.settings.IndexAllWorkspaceFolders {
		folders = folders[:1]
	}
	roots := make([]index.ScanRoot, 0, len(folders))
	for _, folder := range folders {
		path := pathFromURI(folder.URI)
		if path != "" {
			roots = append(roots, index.ScanRoot{Path: path, Kind: index.ScanRootWorkspace, Label: "workspace"})
		}
	}
	return roots
}

func (s *Server) refreshWorkspaceIndexes() {
	s.manager.SetWorkspaceRoots(s.selectedWorkspaceRoots())
	s.manager.SetExtraRoots(scanRootsFromSettings(s.settings))
	s.reapplyOpenDocuments()
}

func (s *Server) reapplyOpenDocuments() {
	s.documentsMu.RLock()
	documents := make(map[string]string, len(s.documents))
	for uri, doc := range s.documents {
		documents[uri] = doc.source
	}
	s.documentsMu.RUnlock()
	for uri, content := range documents {
		s.manager.UpdateDocument(uri, content)
	}
}

func (s *Server) updateWorkspaceFolders(event workspaceFoldersChangeEvent) {
	removed := make(map[string]struct{}, len(event.Removed))
	for _, folder := range event.Removed {
		removed[folder.URI] = struct{}{}
	}
	folders := make([]workspaceFolder, 0, len(s.workspaceFolders)+len(event.Added))
	seen := make(map[string]struct{}, cap(folders))
	for _, folder := range s.workspaceFolders {
		if _, ok := removed[folder.URI]; ok {
			continue
		}
		folders = append(folders, folder)
		seen[folder.URI] = struct{}{}
	}
	for _, folder := range event.Added {
		if _, ok := seen[folder.URI]; ok {
			continue
		}
		folders = append(folders, folder)
		seen[folder.URI] = struct{}{}
	}
	s.workspaceFolders = folders
}

func (s *Server) updateWatchedFiles(changes []fileEvent) error {
	if s.manager == nil {
		return nil
	}
	archiveChanged := false
	sourceChanged := false
	var directories []string
	for _, change := range changes {
		path := pathFromURI(change.URI)
		if change.Type < 1 || change.Type > 3 {
			continue
		}
		info, err := os.Stat(path)
		if (err == nil && info.IsDir()) || (change.Type == 3 && s.manager.HasIndexedDescendants(path)) || (!isSupportedWatchedPath(path) && change.Type == 3) {
			directories = append(directories, path)
			continue
		}
		if !isSupportedWatchedPath(path) || !s.manager.IsScanPath(path) {
			continue
		}
		sourceChanged = true
		if strings.EqualFold(filepath.Ext(path), ".xetolib") {
			archiveChanged = true
		}
		if change.Type == 3 {
			if content, open := s.document(change.URI); open {
				s.manager.UpdateDocument(change.URI, content)
				continue
			}
			s.manager.RemoveDocument(change.URI)
			continue
		}
		if strings.EqualFold(filepath.Ext(path), ".xetolib") {
			if err := s.manager.UpdateArchive(change.URI); err != nil {
				serverLog.Printf("archive update rejected %s: %v", path, err)
			}
			continue
		}
		if content, ok := s.document(change.URI); ok {
			s.manager.UpdateDocument(change.URI, content)
			continue
		}
		if content, err := os.ReadFile(path); err == nil {
			s.manager.UpdateDocument(change.URI, string(content))
		}
	}
	if len(directories) > 0 && s.manager.ReconcilePaths(directories) {
		s.reapplyOpenDocuments()
		archiveChanged, sourceChanged = true, true
	}
	if archiveChanged {
		if err := s.writeNotification("axonLsp/archiveSourcesChanged", struct{}{}); err != nil {
			return err
		}
	}
	if sourceChanged {
		return s.publishOpenDiagnostics()
	}
	return nil
}

func (s *Server) reconcileSources(paths []string) error {
	if s.manager == nil || !s.manager.ReconcilePaths(paths) {
		return nil
	}
	s.reapplyOpenDocuments()
	if err := s.writeNotification("axonLsp/archiveSourcesChanged", struct{}{}); err != nil {
		return err
	}
	return s.publishOpenDiagnostics()
}

func (s *Server) isSelectedWorkspacePath(path string) bool {
	for _, root := range s.selectedWorkspaceRoots() {
		rel, err := filepath.Rel(root.Path, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func isSupportedWatchedPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".axon", ".trio", ".fan", ".xeto", ".xetolib":
		return true
	default:
		return false
	}
}

func parseModeSetting(value string) index.Mode {
	switch strings.TrimSpace(strings.ToLower(value)) {
	case string(index.ModeDefs):
		return index.ModeDefs
	case string(index.ModeSpecs):
		return index.ModeSpecs
	default:
		return index.ModeAuto
	}
}

func (s *Server) handleDocumentSymbols(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, []index.DocumentSymbol{}, nil)
	}
	var params documentSymbolParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	return s.writeResponse(msg.ID, s.manager.GetDocumentSymbols(params.TextDocument.URI), nil)
}

func (s *Server) handleWorkspaceSymbols(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, []index.WorkspaceSymbol{}, nil)
	}
	var params workspaceSymbolParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	return s.writeResponse(msg.ID, s.manager.GetWorkspaceSymbols(params.Query), nil)
}

func (s *Server) handleDefinition(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, nil, nil)
	}
	var params definitionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	line, inComment, ok := s.maskedLineAt(params.TextDocument.URI, params.Position)
	if !ok || inComment {
		return s.writeResponse(msg.ID, nil, nil)
	}
	if regionResult, handled, err := s.handleEmbeddedDefinition(params.TextDocument.URI, params.Position, msg.ID); handled {
		serverLog.Printf("definition xeto dispatch uri=%s pos=%d:%d handled=%t", params.TextDocument.URI, params.Position.Line, params.Position.Character, true)
		if err != nil {
			return err
		}
		return s.writeResponse(msg.ID, regionResult, nil)
	}
	if strings.HasSuffix(pathFromURI(params.TextDocument.URI), ".xeto") {
		syntax := s.xetoDocument(params.TextDocument.URI)
		if syntax == nil {
			return s.writeResponse(msg.ID, nil, nil)
		}
		name := syntax.NameAt(params.Position.Line, params.Position.Character)
		if slots := s.manager.XetoSlotsAt(params.TextDocument.URI, params.Position); len(slots) != 0 && slots[0].Name == name {
			return s.writeResponse(msg.ID, slotDefinitions(slots), nil)
		}
		return s.writeResponse(msg.ID, s.manager.XetoDefinitions(params.TextDocument.URI, name), nil)
	}
	match, ok := resolver.WordAt(line, params.Position.Character)
	if !ok {
		return s.writeResponse(msg.ID, nil, nil)
	}
	return s.writeResponse(msg.ID, s.functionDefinition(match.Word, params.TextDocument.URI), nil)
}

func (s *Server) handleHover(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, nil, nil)
	}
	var params hoverParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	line, inComment, ok := s.maskedLineAt(params.TextDocument.URI, params.Position)
	if !ok || inComment {
		return s.writeResponse(msg.ID, nil, nil)
	}
	if axon.RefLiteralAt(line, params.Position.Character) {
		hover := &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: "**literal**: `Ref`"}}
		return s.writeResponse(msg.ID, hover, nil)
	}
	if hover, handled, err := s.handleEmbeddedHover(params.TextDocument.URI, params.Position); handled {
		serverLog.Printf("hover xeto dispatch uri=%s pos=%d:%d handled=%t", params.TextDocument.URI, params.Position.Line, params.Position.Character, true)
		if err != nil {
			return err
		}
		return s.writeResponse(msg.ID, hover, nil)
	}
	if strings.HasSuffix(pathFromURI(params.TextDocument.URI), ".xeto") {
		syntax := s.xetoDocument(params.TextDocument.URI)
		if syntax == nil {
			return s.writeResponse(msg.ID, nil, nil)
		}
		name := syntax.NameAt(params.Position.Line, params.Position.Character)
		if slots := s.manager.XetoSlotsAt(params.TextDocument.URI, params.Position); len(slots) != 0 && slots[0].Name == name {
			return s.writeResponse(msg.ID, slotHover(slots), nil)
		}
		sites := s.manager.XetoSites(params.TextDocument.URI, name)
		if len(sites) == 1 {
			site := sites[0]
			text := "**" + site.Qualified() + "**"
			if site.Base != "" {
				text += ": `" + site.Base + "`"
			}
			if site.Doc != "" {
				text += "\n\n" + site.Doc
			}
			return s.writeResponse(msg.ID, index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: text}}, nil)
		}
		return s.writeResponse(msg.ID, nil, nil)
	}
	match, ok := resolver.WordAt(line, params.Position.Character)
	if !ok {
		return s.writeResponse(msg.ID, nil, nil)
	}
	fn, found := s.manager.FindFunctionForURI(match.Word, params.TextDocument.URI)
	if !found {
		return s.writeResponse(msg.ID, nil, nil)
	}
	_ = fn
	hover := s.manager.BuildHoverForURI(match.Word, params.TextDocument.URI)
	return s.writeResponse(msg.ID, hover, nil)
}

func (s *Server) handleSignatureHelp(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, nil, nil)
	}
	var params signatureHelpParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	_, inComment, ok := s.maskedLineAt(params.TextDocument.URI, params.Position)
	if !ok || inComment {
		return s.writeResponse(msg.ID, nil, nil)
	}
	if help, handled, err := s.handleEmbeddedSignatureHelp(params.TextDocument.URI, params.Position); handled {
		serverLog.Printf("signatureHelp xeto dispatch uri=%s pos=%d:%d handled=%t", params.TextDocument.URI, params.Position.Line, params.Position.Character, true)
		if err != nil {
			return err
		}
		return s.writeResponse(msg.ID, help, nil)
	}
	if strings.HasSuffix(pathFromURI(params.TextDocument.URI), ".xeto") {
		serverLog.Printf("signatureHelp xeto miss uri=%s pos=%d:%d", params.TextDocument.URI, params.Position.Line, params.Position.Character)
	}
	if strings.HasSuffix(pathFromURI(params.TextDocument.URI), ".xeto") {
		return s.writeResponse(msg.ID, nil, nil)
	}
	if source, pos, found := s.signatureSource(params.TextDocument.URI, params.Position); found {
		return s.writeResponse(msg.ID, s.signatureHelpAt(params.TextDocument.URI, source, pos, scope.Analyze(source, nil), nil), nil)
	}
	return s.writeResponse(msg.ID, nil, nil)
}

func (s *Server) handleReferences(msg requestMessage) error {
	if s.manager == nil {
		return s.writeResponse(msg.ID, []index.Location{}, nil)
	}
	var params referenceParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	line, inComment, ok := s.maskedLineAt(params.TextDocument.URI, params.Position)
	if !ok || inComment {
		return s.writeResponse(msg.ID, []index.Location{}, nil)
	}
	match, ok := resolver.WordAt(line, params.Position.Character)
	if !ok {
		return s.writeResponse(msg.ID, []index.Location{}, nil)
	}
	return s.writeResponse(msg.ID, s.manager.GetReferences(match.Word), nil)
}

func (s *Server) handleDocumentHighlights(msg requestMessage) error {
	var params documentHighlightParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	doc, ok := s.documentSource(params.TextDocument.URI)
	if !ok {
		return s.writeResponse(msg.ID, []documentHighlight{}, nil)
	}
	for _, pair := range axonKeywordPairsForDocument(params.TextDocument.URI, doc) {
		if keywordContains(pair.Open, params.Position) || keywordContains(pair.Close, params.Position) {
			return s.writeResponse(msg.ID, []documentHighlight{
				{Range: keywordRange(pair.Open), Kind: 1},
				{Range: keywordRange(pair.Close), Kind: 1},
			}, nil)
		}
	}
	return s.writeResponse(msg.ID, []documentHighlight{}, nil)
}

func (s *Server) handleFoldingRanges(msg requestMessage) error {
	var params foldingRangeParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return err
	}
	doc, ok := s.documentSource(params.TextDocument.URI)
	if !ok {
		return s.writeResponse(msg.ID, []foldingRange{}, nil)
	}
	pairs := axonKeywordPairsForDocument(params.TextDocument.URI, doc)
	ranges := make([]foldingRange, 0, len(pairs))
	if strings.HasSuffix(params.TextDocument.URI, ".xeto") {
		if syntax := s.xetoDocument(params.TextDocument.URI); syntax != nil {
			ranges = hostFolds(syntax.Host())
		}
	}
	seen := map[[2]int]struct{}{}
	for _, pair := range pairs {
		if pair.Close.Line-pair.Open.Line <= 1 {
			continue
		}
		key := [2]int{pair.Open.Line, pair.Close.Line - 1}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		ranges = append(ranges, foldingRange{StartLine: key[0], EndLine: key[1]})
	}
	return s.writeResponse(msg.ID, ranges, nil)
}

func axonKeywordPairsForDocument(uri, doc string) []parser.KeywordPair {
	pairs := []parser.KeywordPair{}
	switch strings.ToLower(filepath.Ext(pathFromURI(uri))) {
	case ".trio":
		for _, region := range trio.ExtractAxonRegions(doc) {
			pairs = append(pairs, parser.ParseKeywordPairs(region.Text, region.StartLine)...)
		}
	case ".xeto":
		for _, fn := range xeto.ParseURIContent(uri, doc) {
			if fn.Embedded != nil {
				pairs = append(pairs, parser.ParseKeywordPairs(fn.Embedded.Text, fn.Embedded.StartLine)...)
			}
		}
	case ".axon":
		pairs = parser.ParseKeywordPairs(doc, 0)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].Open.Line == pairs[j].Open.Line {
			return pairs[i].Open.Start < pairs[j].Open.Start
		}
		return pairs[i].Open.Line < pairs[j].Open.Line
	})
	return pairs
}

func keywordContains(keyword parser.KeywordRange, position index.Position) bool {
	return position.Line == keyword.Line && position.Character >= keyword.Start && position.Character <= keyword.End
}

func keywordRange(keyword parser.KeywordRange) index.Range {
	return index.Range{
		Start: index.Position{Line: keyword.Line, Character: keyword.Start},
		End:   index.Position{Line: keyword.Line, Character: keyword.End},
	}
}

func (s *Server) publishDiagnostics(uri string, saved ...bool) error {
	if s.manager == nil {
		return nil
	}
	if strings.HasPrefix(uri, "axon-ext:/") {
		ds := s.manager.DuplicateDiagnostics()[uri]
		if len(ds) == 0 && len(s.lastDuplicates[uri]) == 0 {
			return nil
		}
		return s.writeNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: append([]index.Diagnostic{}, ds...)})
	}

	ext := strings.ToLower(filepath.Ext(pathFromURI(uri)))
	if ext != ".trio" && ext != ".xeto" && ext != ".xetod" {
		return nil
	}

	doc, ok := s.document(uri)
	if !ok {
		path := pathFromURI(uri)
		content, err := os.ReadFile(path)
		if err == nil {
			doc = string(content)
			ok = true
		}
	}
	if !ok {
		return nil
	}
	diagnostics := []index.Diagnostic{}
	if ext == ".trio" {
		diagnostics = append(diagnostics, diag.ValidateWithMissingArgumentWarnings(uri, doc, s.manager, s.warnMissingArguments())...)
	} else {
		syntax := s.xetoDocument(uri)
		if syntax == nil {
			return nil
		}
		if ext == ".xeto" {
			diagnostics = append(diagnostics, s.validateEmbeddedFunctions(uri, syntax.Functions(uri))...)
			diagnostics = append(diagnostics, s.manager.DuplicateDiagnostics()[uri]...)
			if filepath.Base(pathFromURI(uri)) == "lib.xeto" {
				diagnostics = append(diagnostics, s.manifestDiagnostics(syntax)...)
			}
		}
		for _, issue := range syntax.StructuralErrors(len(saved) > 0 && saved[0]) {
			diagnostics = append(diagnostics, index.Diagnostic{
				Range:   index.Range{Start: index.Position{Line: issue.Line, Character: issue.Character}, End: index.Position{Line: issue.Line, Character: issue.Character + issue.Length}},
				Message: issue.Message, Severity: 1,
			})
		}
	}
	return s.writeNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: diagnostics})
}

func (s *Server) functionDefinition(name, uri string) any {
	loc := s.manager.GetDefinitionForURI(name, uri)
	if loc != nil && strings.HasSuffix(loc.URI, ".xeto") {
		if sites := s.manager.XetoDefinitions(loc.URI, name); len(sites) > 1 {
			return sites
		}
	}
	return loc
}

func (s *Server) handleEmbeddedDefinition(uri string, pos index.Position, _ json.RawMessage) (any, bool, error) {
	region, _, innerPos, ok := s.embeddedRegionAt(uri, pos)
	if !ok {
		return nil, false, nil
	}
	line, ok := region.innerLine(innerPos.Line)
	if !ok {
		return nil, true, nil
	}
	match, ok := resolver.WordAt(line, innerPos.Character)
	if !ok {
		return nil, true, nil
	}
	return s.functionDefinition(match.Word, uri), true, nil
}

func (s *Server) handleEmbeddedHover(uri string, pos index.Position) (*index.Hover, bool, error) {
	region, fn, innerPos, ok := s.embeddedRegionAt(uri, pos)
	if !ok {
		return nil, false, nil
	}
	line, ok := region.innerLine(innerPos.Line)
	if !ok {
		return nil, true, nil
	}
	if typeName, ok := literalAt(line, innerPos.Character); ok {
		return &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: fmt.Sprintf("**literal**: `%s`", typeName)}}, true, nil
	}
	match, ok := resolver.WordAt(line, innerPos.Character)
	if !ok {
		return nil, true, nil
	}
	if fn != nil {
		if binding, found := embeddedScopeModel(region, fn).Resolve(match.Word, innerPos.Line); found {
			if binding.Type != "" {
				return &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: fmt.Sprintf("**%s**: `%s`\n\nParameter of `%s`.", match.Word, binding.Type, fn.Name)}}, true, nil
			}
			if binding.Parameter {
				return &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: fmt.Sprintf("**%s**: `unknown`\n\nScoped function parameter.", match.Word)}}, true, nil
			}
			if typeName, source, inferred := s.embeddedLocalType(uri, region, innerPos.Line, match.Word, fn); inferred {
				return &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: fmt.Sprintf("**%s**: `%s`\n\nInferred from %s.", match.Word, typeName, source)}}, true, nil
			}
			return &index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: fmt.Sprintf("**%s**: `unknown`\n\nScoped variable.", match.Word)}}, true, nil
		}
	}
	hover := s.manager.BuildHoverForURI(match.Word, uri)
	return hover, true, nil
}

func (s *Server) embeddedLocalType(uri string, region embeddedRegionView, lineNumber int, name string, owner *xeto.ParsedFunction) (string, string, bool) {
	typ, known := s.embeddedExpressionType(uri, region, lineNumber, name, owner)
	return typ, "the expression", known
}

func (s *Server) embeddedExpressionType(uri string, region embeddedRegionView, lineNumber int, expression string, owner *xeto.ParsedFunction) (string, bool) {
	line, _ := region.innerLine(lineNumber)
	typ, known := s.embeddedExpressionRef(uri, region, index.Position{Line: lineNumber, Character: len(utf16.Encode([]rune(line)))}, expression, owner)
	name := strings.TrimPrefix(typ.Name, "sys::")
	if name == "None" {
		name = "null"
	}
	return name, known
}

func embeddedScopeModel(region embeddedRegionView, owner *xeto.ParsedFunction) *scope.Model {
	var params map[string]string
	if owner != nil {
		params = owner.ParamTypes
	}
	return scope.Analyze(strings.Join(region.lines, "\n"), params)
}

func literalAt(line string, character int) (string, bool) {
	if character < 0 {
		return "", false
	}
	result := axon.Parse(line)
	for _, expression := range result.Expressions {
		if typeName, ok := literalTypeAt(expression, character); ok {
			return typeName, true
		}
	}
	return "", false
}

func literalType(value string) (string, bool) {
	result := axon.Parse(strings.TrimSpace(value))
	if len(result.Expressions) != 1 {
		return "", false
	}
	return expressionLiteralType(result.Expressions[0])
}

func literalTypeAt(expression axon.Expr, character int) (string, bool) {
	if expression == nil {
		return "", false
	}
	span := expression.Span()
	if span.Start.Line == 0 && span.End.Line == 0 && character >= span.Start.Character && character <= span.End.Character {
		if typeName, ok := expressionLiteralType(expression); ok {
			return typeName, true
		}
	}
	switch value := expression.(type) {
	case *axon.GroupExpr:
		return literalTypeAt(value.Expression, character)
	case *axon.UnaryExpr:
		return literalTypeAt(value.Operand, character)
	case *axon.BinaryExpr:
		if typeName, ok := literalTypeAt(value.Left, character); ok {
			return typeName, true
		}
		return literalTypeAt(value.Right, character)
	case *axon.MemberExpr:
		return literalTypeAt(value.Receiver, character)
	case *axon.TrapExpr:
		return literalTypeAt(value.Receiver, character)
	case *axon.CallExpr:
		if typeName, ok := literalTypeAt(value.Callee, character); ok {
			return typeName, true
		}
		for _, argument := range value.Arguments {
			if typeName, ok := literalTypeAt(argument, character); ok {
				return typeName, true
			}
		}
	case *axon.IndexExpr:
		if typeName, ok := literalTypeAt(value.Receiver, character); ok {
			return typeName, true
		}
		return literalTypeAt(value.Index, character)
	case *axon.ListExpr:
		for _, element := range value.Elements {
			if typeName, ok := literalTypeAt(element, character); ok {
				return typeName, true
			}
		}
	case *axon.MapExpr:
		for _, entry := range value.Entries {
			if typeName, ok := literalTypeAt(entry.Key, character); ok {
				return typeName, true
			}
			if typeName, ok := literalTypeAt(entry.Value, character); ok {
				return typeName, true
			}
		}
	case *axon.IfExpr:
		for _, child := range []axon.Expr{value.Condition, value.Then, value.Else} {
			if typeName, ok := literalTypeAt(child, character); ok {
				return typeName, true
			}
		}
	case *axon.SequenceExpr:
		for _, child := range value.Expressions {
			if typeName, ok := literalTypeAt(child, character); ok {
				return typeName, true
			}
		}
	case *axon.LambdaExpr:
		return literalTypeAt(value.Body, character)
	case *axon.TryExpr:
		if typeName, ok := literalTypeAt(value.Body, character); ok {
			return typeName, true
		}
		return literalTypeAt(value.Catch, character)
	case *axon.ControlExpr:
		return literalTypeAt(value.Expression, character)
	}
	return "", false
}

func expressionLiteralType(expression axon.Expr) (string, bool) {
	switch value := expression.(type) {
	case *axon.GroupExpr:
		return expressionLiteralType(value.Expression)
	case *axon.UnaryExpr:
		if value.Operator == "-" || value.Operator == "+" {
			if typeName, ok := expressionLiteralType(value.Operand); ok && typeName == "Number" {
				return "Number", true
			}
		}
	case *axon.LiteralExpr:
		typeName, known := axon.LiteralType(value)
		if typeName == "None" {
			typeName = "null"
		}
		return typeName, known
	case *axon.ListExpr:
		return "List", true
	case *axon.MapExpr:
		return "Dict", true
	}
	return "", false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Server) handleEmbeddedSignatureHelp(uri string, pos index.Position) (*index.SignatureHelp, bool, error) {
	region, owner, innerPos, ok := s.embeddedRegionAt(uri, pos)
	if !ok {
		return nil, false, nil
	}
	source := strings.Join(region.lines, "\n")
	help := s.signatureHelpAt(uri, source, axon.Position{Line: innerPos.Line, Character: innerPos.Character}, embeddedScopeModel(region, owner), owner)
	return help, true, nil
}

func callAtPosition(region embeddedRegionView, pos index.Position) (string, int, bool) {
	if pos.Line < 0 || pos.Line >= len(region.lines) {
		return "", 0, false
	}
	character := pos.Character
	if character > len(region.lines[pos.Line]) {
		character = len(region.lines[pos.Line])
	}
	context, ok := axon.CallAt(strings.Join(region.lines, "\n"), axon.Position{Line: pos.Line, Character: character})
	if !ok {
		return "", 0, false
	}
	return context.Name, context.ActiveParameter, true
}

func (s *Server) validateEmbeddedAxon(uri, doc string) []index.Diagnostic {
	return s.validateEmbeddedFunctions(uri, xeto.ParseDocument(doc).Functions(uri))
}

func (s *Server) validateEmbeddedFunctions(uri string, parsed map[string]xeto.ParsedFunction) []index.Diagnostic {
	if len(parsed) == 0 {
		serverLog.Printf("diagnostics xeto no funcs uri=%s", uri)
		return nil
	}
	all := []index.Diagnostic{}
	first := true
	for _, fn := range parsed {
		if fn.Embedded == nil || strings.TrimSpace(fn.Embedded.Text) == "" {
			serverLog.Printf("diagnostics xeto skip fn=%s uri=%s embedded=%t empty=%t", fn.Name, uri, fn.Embedded != nil, fn.Embedded == nil || strings.TrimSpace(fn.Embedded.Text) == "")
			continue
		}
		serverLog.Printf("diagnostics xeto validate fn=%s uri=%s region=%d:%d", fn.Name, uri, fn.Embedded.StartLine, fn.Embedded.EndLine)
		diagnostics := diag.ValidateRegionWithTypes(uri, fn.Embedded.Text, s.manager, first, s.warnMissingArguments(), fn.ParamTypes)
		first = false
		for _, d := range diagnostics {
			all = append(all, mapEmbeddedDiagnostic(fn.Embedded, d))
		}
	}
	if first {
		s.manager.ClearReferencesForURI(uri)
	}
	return all
}

func (s *Server) warnMissingArguments() bool {
	return s.settings.WarnMissingArguments == nil || *s.settings.WarnMissingArguments
}

func (s *Server) publishOpenDiagnostics() error {
	if s.manager != nil {
		current := s.manager.DuplicateDiagnostics()
		// Closed files with collisions also need diagnostics, and an empty
		// notification when a rename/delete in another file clears the error.
		for uri := range s.lastDuplicates {
			if strings.HasPrefix(uri, "axon-ext:/") {
				continue
			}
			if _, open := s.document(uri); !open && len(current[uri]) == 0 {
				if err := s.writeNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: []index.Diagnostic{}}); err != nil {
					return err
				}
			}
		}
		for uri, ds := range current {
			if strings.HasPrefix(uri, "axon-ext:/") {
				continue
			}
			if _, open := s.document(uri); !open {
				if err := s.writeNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: ds}); err != nil {
					return err
				}
			}
		}
	}
	s.documentsMu.RLock()
	uris := make([]string, 0, len(s.documents))
	for uri := range s.documents {
		uris = append(uris, uri)
	}
	s.documentsMu.RUnlock()
	for _, uri := range uris {
		if err := s.publishDiagnostics(uri); err != nil {
			return err
		}
	}
	if s.manager != nil {
		s.lastDuplicates = s.manager.DuplicateDiagnostics()
	}
	return nil
}

type embeddedRegionView struct {
	region *xeto.EmbeddedAxonRegion
	lines  []string
}

func (v embeddedRegionView) innerLine(line int) (string, bool) {
	if line < 0 || line >= len(v.lines) {
		return "", false
	}
	return v.lines[line], true
}

func (s *Server) embeddedRegionAt(uri string, pos index.Position) (embeddedRegionView, *xeto.ParsedFunction, index.Position, bool) {
	if !strings.EqualFold(filepath.Ext(pathFromURI(uri)), ".xeto") {
		return embeddedRegionView{}, nil, index.Position{}, false
	}
	syntax := s.xetoDocument(uri)
	if syntax == nil {
		return embeddedRegionView{}, nil, index.Position{}, false
	}
	fn, region, ok := syntax.EmbeddedAt(uri, pos.Line, pos.Character)
	if !ok {
		serverLog.Printf("embeddedRegionAt miss uri=%s pos=%d:%d", uri, pos.Line, pos.Character)
		return embeddedRegionView{}, nil, index.Position{}, false
	}
	inner := index.Position{Line: pos.Line - region.StartLine, Character: pos.Character}
	serverLog.Printf("embeddedRegionAt hit uri=%s pos=%d:%d fn=%s region=%d:%d inner=%d:%d", uri, pos.Line, pos.Character, embeddedFuncName(fn), region.StartLine, region.EndLine, inner.Line, inner.Character)
	masked := lexer.MaskComments(region.Text)
	return embeddedRegionView{region: region, lines: strings.Split(masked.Text, "\n")}, fn, inner, true
}

func mapEmbeddedDiagnostic(region *xeto.EmbeddedAxonRegion, diagnostic index.Diagnostic) index.Diagnostic {
	return index.Diagnostic{
		Range: index.Range{
			Start: index.Position{Line: region.StartLine + diagnostic.Range.Start.Line, Character: diagnostic.Range.Start.Character},
			End:   index.Position{Line: region.StartLine + diagnostic.Range.End.Line, Character: diagnostic.Range.End.Character},
		},
		Message:  diagnostic.Message,
		Severity: diagnostic.Severity,
	}
}

func embeddedFuncName(fn *xeto.ParsedFunction) string {
	if fn == nil {
		return "<unknown>"
	}
	return fn.Name
}

func (s *Server) lineAt(uri string, lineNumber int) (string, bool) {
	doc, ok := s.documentSource(uri)
	if !ok {
		return "", false
	}
	lines := strings.Split(doc, "\n")
	if lineNumber < 0 || lineNumber >= len(lines) {
		return "", false
	}
	return lines[lineNumber], true
}

func (s *Server) maskedLineAt(uri string, position index.Position) (string, bool, bool) {
	if strings.EqualFold(filepath.Ext(pathFromURI(uri)), ".xeto") {
		if syntax := s.xetoDocument(uri); syntax != nil {
			line, ok := s.lineAt(uri, position.Line)
			if !ok {
				return "", false, false
			}
			if _, region, found := syntax.EmbeddedAt(uri, position.Line, position.Character); found {
				masked := lexer.MaskComments(region.Text)
				return line, masked.IsComment(position.Line-region.StartLine, position.Character), true
			}
			return line, syntax.CommentAt(position.Line, position.Character), true
		}
	}
	masked, ok := s.maskedSource(uri)
	if !ok {
		return "", false, false
	}
	lines := strings.Split(masked.Text, "\n")
	if position.Line < 0 || position.Line >= len(lines) {
		return "", false, false
	}
	return lines[position.Line], masked.IsComment(position.Line, position.Character), true
}

func (s *Server) maskedSource(uri string) (lexer.MaskedSource, bool) {
	doc, ok := s.documentSource(uri)
	if !ok {
		return lexer.MaskedSource{}, false
	}
	return lexer.MaskComments(doc), true
}

func (s *Server) documentSource(uri string) (string, bool) {
	if strings.HasPrefix(uri, "axon-ext:/xetolib/") {
		if s.manager == nil {
			return "", false
		}
		return s.manager.ArchiveContent(uri)
	}
	if strings.HasPrefix(uri, "axon-ext:/") {
		return cache.XetoSource(uri)
	}
	if doc, ok := s.document(uri); ok {
		return doc, true
	}
	content, err := os.ReadFile(pathFromURI(uri))
	if err != nil {
		return "", false
	}
	return string(content), true
}

func (s *Server) setDocument(uri, content string) {
	doc := openDocument{source: content}
	switch strings.ToLower(filepath.Ext(pathFromURI(uri))) {
	case ".xeto", ".xetod":
		doc.xeto = xeto.ParseDocument(content)
	}
	s.documentsMu.Lock()
	defer s.documentsMu.Unlock()
	s.documents[uri] = doc
}

func (s *Server) xetoDocument(uri string) *xeto.Document {
	s.documentsMu.RLock()
	doc := s.documents[uri]
	s.documentsMu.RUnlock()
	if doc.xeto != nil && !strings.HasPrefix(uri, "axon-ext:/") {
		return doc.xeto
	}
	if source, ok := s.documentSource(uri); ok {
		return xeto.ParseDocument(source)
	}
	return nil
}

func (s *Server) document(uri string) (string, bool) {
	s.documentsMu.RLock()
	defer s.documentsMu.RUnlock()
	doc, ok := s.documents[uri]
	return doc.source, ok
}

func (s *Server) readMessage() ([]byte, error) {
	contentLength := 0
	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "content-length:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "Content-Length:"))
			value = strings.TrimSpace(strings.TrimPrefix(value, "content-length:"))
			n, err := strconv.Atoi(value)
			if err != nil {
				return nil, err
			}
			contentLength = n
		}
	}
	if contentLength <= 0 {
		return nil, io.EOF
	}
	payload := make([]byte, contentLength)
	_, err := io.ReadFull(s.reader, payload)
	return payload, err
}

func (s *Server) writeResponse(id json.RawMessage, result any, rpcErr *responseError) error {
	message := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
	if rpcErr != nil {
		message["error"] = rpcErr
	} else {
		message["result"] = result
	}
	return s.writeMessage(message)
}

func (s *Server) writeNotification(method string, params any) error {
	return s.writeMessage(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (s *Server) writeMessage(message any) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = fmt.Fprintf(s.writer, "Content-Length: %d\r\n\r\n", len(payload))
	if err != nil {
		return err
	}
	_, err = io.Copy(s.writer, bytes.NewReader(payload))
	return err
}

func pathFromInitialize(params initializeParams) string {
	if params.RootPath != "" {
		return params.RootPath
	}
	return pathFromURI(params.RootURI)
}

func pathFromURI(uri string) string {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return ""
	}
	if strings.HasPrefix(uri, "file://") {
		parsed, err := url.Parse(uri)
		if err == nil {
			trimmed := parsed.Path
			if parsed.Host != "" && parsed.Host != "localhost" {
				trimmed = "//" + parsed.Host + trimmed
			}
			if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[2] == ':' {
				return filepath.FromSlash(trimmed[1:])
			}
			return filepath.FromSlash(trimmed)
		}
		trimmed := strings.TrimPrefix(uri, "file://")
		if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[2] == ':' {
			return filepath.FromSlash(trimmed[1:])
		}
		return filepath.FromSlash(trimmed)
	}
	return uri
}
