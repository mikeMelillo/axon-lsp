"use strict";
var __createBinding = (this && this.__createBinding) || (Object.create ? (function(o, m, k, k2) {
    if (k2 === undefined) k2 = k;
    var desc = Object.getOwnPropertyDescriptor(m, k);
    if (!desc || ("get" in desc ? !m.__esModule : desc.writable || desc.configurable)) {
      desc = { enumerable: true, get: function() { return m[k]; } };
    }
    Object.defineProperty(o, k2, desc);
}) : (function(o, m, k, k2) {
    if (k2 === undefined) k2 = k;
    o[k2] = m[k];
}));
var __setModuleDefault = (this && this.__setModuleDefault) || (Object.create ? (function(o, v) {
    Object.defineProperty(o, "default", { enumerable: true, value: v });
}) : function(o, v) {
    o["default"] = v;
});
var __importStar = (this && this.__importStar) || (function () {
    var ownKeys = function(o) {
        ownKeys = Object.getOwnPropertyNames || function (o) {
            var ar = [];
            for (var k in o) if (Object.prototype.hasOwnProperty.call(o, k)) ar[ar.length] = k;
            return ar;
        };
        return ownKeys(o);
    };
    return function (mod) {
        if (mod && mod.__esModule) return mod;
        var result = {};
        if (mod != null) for (var k = ownKeys(mod), i = 0; i < k.length; i++) if (k[i] !== "default") __createBinding(result, mod, k[i]);
        __setModuleDefault(result, mod);
        return result;
    };
})();
Object.defineProperty(exports, "__esModule", { value: true });
exports.activate = activate;
exports.deactivate = deactivate;
const path = __importStar(require("path"));
const fs = __importStar(require("fs"));
const props_1 = require("./props");
const resolution_1 = require("./resolution");
const scaffold_1 = require("./scaffold");
const vscode_1 = require("vscode");
const node_1 = require("vscode-languageclient/node");
let client;
let showResolution;
function activate(context) {
    registerMcpProvider(context);
    context.subscriptions.push(vscode_1.commands.registerCommand('axonLsp.showResolution', () => {
        return showResolution?.() ?? vscode_1.window.showInformationMessage('Open an Axon, Trio, or Xeto source file to view its resolution.');
    }));
    (0, scaffold_1.registerFuncScaffold)(context, async (document, position) => {
        if (!client) {
            return false;
        }
        return client.sendRequest('axonLsp/canScaffoldFunc', { textDocument: { uri: document.uri.toString() }, position });
    });
    // The development host should be useful immediately, even when VS Code
    // restores an unrelated editor instead of an Axon document. In normal use
    // keep the language server lazy and start it when the first Axon-family
    // document is opened.
    if (context.extensionMode !== vscode_1.ExtensionMode.Development && !hasAxonDocumentOpen()) {
        const listener = vscode_1.workspace.onDidOpenTextDocument(document => {
            if (!isAxonDocument(document)) {
                return;
            }
            listener.dispose();
            startLanguageClient(context);
        });
        context.subscriptions.push(listener);
        return;
    }
    startLanguageClient(context);
}
function registerMcpProvider(context) {
    // Keep the language client usable on older VS Code versions.
    if (!vscode_1.lm?.registerMcpServerDefinitionProvider || !vscode_1.McpStdioServerDefinition)
        return;
    const changed = new vscode_1.EventEmitter();
    context.subscriptions.push(changed, vscode_1.workspace.onDidChangeWorkspaceFolders(() => changed.fire()), vscode_1.workspace.onDidGrantWorkspaceTrust(() => changed.fire()), vscode_1.workspace.onDidChangeConfiguration(event => {
        if (event.affectsConfiguration('axonLsp'))
            changed.fire();
    }), vscode_1.lm.registerMcpServerDefinitionProvider('axonLsp.review', {
        onDidChangeMcpServerDefinitions: changed.event,
        provideMcpServerDefinitions() {
            if (!vscode_1.workspace.isTrusted)
                return [];
            const folders = (vscode_1.workspace.workspaceFolders ?? []).filter(folder => folder.uri.scheme === 'file');
            if (!folders.length)
                return [];
            let binary;
            try {
                binary = resolveServerBinary(context);
            }
            catch {
                return [];
            }
            const settings = readServerSettings();
            const selected = settings.indexAllWorkspaceFolders ? folders : folders.slice(0, 1);
            return selected.map(folder => {
                const args = ['mcp', '--workspace', folder.uri.fsPath, '--mode', settings.mode];
                if (settings.ignoreBundledXetoCache)
                    args.push('--ignore-bundled-xeto-cache');
                if (!settings.warnMissingArguments)
                    args.push('--warn-missing-arguments=false');
                for (const root of settings.externalPaths)
                    args.push('--external-path', path.resolve(root));
                for (const other of selected) {
                    if (other !== folder)
                        args.push('--include-workspace', other.uri.fsPath);
                }
                const label = selected.length === 1 ? 'Axon Review' : `Axon Review (${folder.name})`;
                const definition = new vscode_1.McpStdioServerDefinition(label, binary, args, {}, context.extension.packageJSON.version);
                definition.cwd = folder.uri;
                return definition;
            });
        },
        resolveMcpServerDefinition: definition => vscode_1.workspace.isTrusted ? definition : undefined
    }));
}
function hasAxonDocumentOpen() {
    return vscode_1.workspace.textDocuments.some(isAxonDocument)
        || (vscode_1.window.activeTextEditor !== undefined && isAxonDocument(vscode_1.window.activeTextEditor.document));
}
function isAxonDocument(document) {
    return ['axon', 'trio', 'xeto', 'fantom'].includes(document.languageId)
        || /\.(axon|trio|xetod?|fan)$/i.test(document.uri.path);
}
function startLanguageClient(context) {
    if (client) {
        return;
    }
    // 1. Create the output channel immediately so it appears in the dropdown
    const outputChannel = vscode_1.window.createOutputChannel('Axon Language Server');
    outputChannel.appendLine('Axon Extension Activating...');
    let serverBinary;
    try {
        serverBinary = resolveServerBinary(context);
    }
    catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        outputChannel.appendLine(`Failed to resolve server binary: ${message}`);
        void vscode_1.window.showErrorMessage(`Axon LSP failed to start: ${message}`);
        return;
    }
    outputChannel.appendLine(`Using server binary: ${serverBinary}`);
    let activeDir = projectDirectory(vscode_1.window.activeTextEditor?.document);
    let resolution = readProjectResolution(activeDir);
    let settings = resolution.settings;
    logWorkspaceIndexWarning(outputChannel, settings.indexAllWorkspaceFolders);
    // 3. Server options: how to launch the Go process
    const serverOptions = {
        command: serverBinary,
        args: [],
        transport: node_1.TransportKind.stdio,
        options: { env: { ...process.env } }
    };
    // 4. Client options: which files to watch and where to log
    const sourcePattern = '**/*.{trio,axon,fan,xeto,xetolib}';
    const workspaceWatcher = vscode_1.workspace.createFileSystemWatcher(sourcePattern);
    context.subscriptions.push(workspaceWatcher);
    const clientOptions = {
        // Must match the language ID in package.json
        documentSelector: [
            { scheme: 'file', language: 'axon' },
            { scheme: 'file', language: 'trio' },
            { scheme: 'file', language: 'xeto' },
            { scheme: 'axon-ext', pattern: '**/*.xeto' },
            { scheme: 'file', language: 'fantom' },
            { scheme: 'file', pattern: '**/*.fan' },
            { scheme: 'file', pattern: '**/*.xeto' }
        ],
        initializationOptions: {
            settings
        },
        synchronize: {
            // Notify the server about file changes in the workspace
            fileEvents: workspaceWatcher
        },
        outputChannel: outputChannel,
        traceOutputChannel: vscode_1.window.createOutputChannel('Axon LSP Trace'),
        // Definition requests must remain side-effect free. VS Code can issue
        // them for Ctrl-hover as well as explicit navigation commands.
    };
    // 5. Create and start the client
    const languageClient = new node_1.LanguageClient('axonLspClient', 'Axon Language Server', serverOptions, clientOptions);
    client = languageClient;
    outputChannel.appendLine('Starting Language Client...');
    const sourceChanges = new vscode_1.EventEmitter();
    context.subscriptions.push(sourceChanges);
    languageClient.onNotification('axonLsp/archiveSourcesChanged', () => {
        for (const document of vscode_1.workspace.textDocuments) {
            if (document.uri.scheme === 'axon-ext' && document.uri.path.startsWith('/xetolib/')) {
                sourceChanges.fire(document.uri);
            }
        }
    });
    const clientReady = languageClient.start();
    const resolutionView = (0, resolution_1.createResolutionView)(context, () => {
        const active = vscode_1.window.activeTextEditor?.document;
        const document = active && (active.uri.scheme === 'file' || active.uri.scheme === 'axon-ext') && isAxonDocument(active)
            ? active : undefined;
        return {
            document, directory: activeDir, configuredPaths: resolution.configuredPaths, props: resolution.props,
            hasWorkspace: Boolean(vscode_1.workspace.workspaceFolders?.length), bundled: !settings.ignoreBundledXetoCache
        };
    }, async (document) => {
        await clientReady;
        return languageClient.sendRequest('axonLsp/resolutionContext', {
            textDocument: { uri: document.uri.toString() }
        });
    });
    showResolution = resolutionView.show;
    resolutionView.refresh();
    context.subscriptions.push(vscode_1.workspace.registerTextDocumentContentProvider('axon-ext', {
        onDidChange: sourceChanges.event,
        provideTextDocumentContent: async (uri) => {
            await clientReady;
            try {
                return await languageClient.sendRequest('axonLsp/embeddedDocument', { uri: uri.toString() });
            }
            catch (err) {
                if (uri.path.startsWith('/xetolib/') && err instanceof Error && 'code' in err && err.code === -32602) {
                    return '// Archive source is no longer available. It may have been removed or replaced.';
                }
                throw err;
            }
        }
    }));
    clientReady.catch(err => {
        outputChannel.appendLine(`Failed to start client: ${err}`);
    });
    let externalWatchers = [];
    let reconcileTimer;
    let retryTimer;
    let reconcileStarted = 0;
    let reconcilePaths = new Map();
    let reconcileActive = false;
    let watcherGeneration = 0;
    let watchersDisposed = false;
    function flushReconcile() {
        reconcileTimer = undefined;
        if (watchersDisposed || reconcileActive || !reconcilePaths.size) {
            return;
        }
        const batch = reconcilePaths;
        reconcilePaths = new Map();
        reconcileStarted = 0;
        reconcileActive = true;
        const generation = watcherGeneration;
        const retries = [...batch].filter(([, retry]) => retry).map(([uri]) => uri);
        const send = async (attempt) => {
            try {
                await clientReady;
                if (watchersDisposed || generation !== watcherGeneration) {
                    return;
                }
                await languageClient.sendNotification('axonLsp/reconcileSources', {
                    uris: attempt === 0 ? [...batch.keys()] : retries
                });
            }
            catch (err) {
                outputChannel.appendLine(`Failed to reconcile sources: ${err}`);
            }
            if (watchersDisposed || generation !== watcherGeneration) {
                return;
            }
            // A detached batch has at most two retries; fresh events cannot reset it.
            if (retries.length && attempt < 2) {
                retryTimer = setTimeout(() => {
                    retryTimer = undefined;
                    void send(attempt + 1);
                }, attempt === 0 ? 750 : 1500);
            }
            else {
                reconcileActive = false;
                if (!reconcileTimer) {
                    flushReconcile();
                }
            }
        };
        void send(0);
    }
    function scheduleReconcile(uri, retry) {
        const key = uri.toString();
        reconcilePaths.set(key, retry || reconcilePaths.get(key) === true);
        if (!reconcileStarted) {
            reconcileStarted = Date.now();
        }
        if (reconcileTimer) {
            clearTimeout(reconcileTimer);
        }
        reconcileTimer = setTimeout(flushReconcile, Math.max(0, Math.min(250, 1000 - (Date.now() - reconcileStarted))));
    }
    function updateExternalWatchers() {
        externalWatchers.forEach(watcher => watcher.dispose());
        externalWatchers = [];
        watcherGeneration++;
        reconcileActive = false;
        if (reconcileTimer) {
            clearTimeout(reconcileTimer);
            reconcileTimer = undefined;
        }
        if (retryTimer) {
            clearTimeout(retryTimer);
            retryTimer = undefined;
        }
        reconcilePaths.clear();
        reconcileStarted = 0;
        const folders = vscode_1.workspace.workspaceFolders ?? [];
        const selected = settings.indexAllWorkspaceFolders ? folders : folders.slice(0, 1);
        const roots = [...new Set([...selected.map(folder => folder.uri.fsPath), ...settings.externalPaths].map(root => path.resolve(root)))];
        for (const root of roots) {
            // Anchor one level above the nearest existing parent to observe its
            // deletion too. Higher ancestor deletion is outside this boundary.
            let base = path.dirname(root);
            while (!fs.existsSync(base) && path.dirname(base) !== base) {
                base = path.dirname(base);
            }
            base = path.dirname(base);
            const segments = path.relative(base, root).split(path.sep).filter(Boolean)
                .map(segment => segment.replace(/[\[\]*?{}]/g, character => `[${character}]`));
            const prefixes = segments.map((_, i) => segments.slice(0, i + 1).join('/'));
            const rootPattern = prefixes[prefixes.length - 1] ?? '';
            const children = Array.from({ length: 5 }, (_, i) => [rootPattern, ...Array(i + 1).fill('*')].filter(Boolean).join('/'));
            const pattern = `{${[...prefixes, ...children].join(',')}}`;
            const watcher = vscode_1.workspace.createFileSystemWatcher(new vscode_1.RelativePattern(vscode_1.Uri.file(base), pattern));
            externalWatchers.push(watcher);
            const relevant = (uri) => {
                const relative = path.relative(root, uri.fsPath);
                const ancestor = path.relative(uri.fsPath, root);
                const inside = relative === '' || (!relative.startsWith(`..${path.sep}`) && relative !== '..' && !path.isAbsolute(relative));
                const parent = ancestor === '' || (!ancestor.startsWith(`..${path.sep}`) && ancestor !== '..' && !path.isAbsolute(ancestor));
                return parent || (inside && relative.split(path.sep).length <= 5);
            };
            const notify = (uri, type) => {
                if (!relevant(uri)) {
                    return;
                }
                const source = /\.(trio|axon|fan|xeto|xetolib)$/i.test(uri.fsPath);
                let directory = false;
                if (type === 1) {
                    try {
                        directory = fs.statSync(uri.fsPath).isDirectory();
                    }
                    catch {
                        // A create/delete race is handled by the deletion event.
                    }
                }
                const archive = /\.xetolib$/i.test(uri.fsPath);
                if (directory || archive) {
                    scheduleReconcile(uri, true);
                }
                else if (type === 3) {
                    // Eligibility is checked cheaply on the server, including
                    // directories named like sources. Unknown files get no retries.
                    scheduleReconcile(uri, false);
                }
                // Workspace sources are already synchronized by workspaceWatcher.
                if (directory || !source || folders.some(folder => {
                    const relative = path.relative(folder.uri.fsPath, uri.fsPath);
                    return relative === '' || (!relative.startsWith(`..${path.sep}`) && relative !== '..' && !path.isAbsolute(relative));
                })) {
                    return;
                }
                const generation = watcherGeneration;
                void clientReady.then(() => {
                    if (!watchersDisposed && generation === watcherGeneration) {
                        return languageClient.sendNotification('workspace/didChangeWatchedFiles', {
                            changes: [{ uri: uri.toString(), type }]
                        });
                    }
                }).catch(err => outputChannel.appendLine(`Failed to notify external source change: ${err}`));
            };
            externalWatchers.push(watcher.onDidCreate(uri => notify(uri, 1)), watcher.onDidChange(uri => notify(uri, 2)), watcher.onDidDelete(uri => notify(uri, 3)));
        }
    }
    updateExternalWatchers();
    let propsWatchers = [];
    function refreshProps() {
        resolution = readProjectResolution(activeDir);
        const next = resolution.settings;
        if (JSON.stringify(settings.externalPaths) !== JSON.stringify(next.externalPaths)) {
            settings = next;
            updateExternalWatchers();
            void languageClient.sendNotification('workspace/didChangeConfiguration', { settings });
        }
        watchProps();
        resolutionView.refresh();
    }
    function watchProps() {
        propsWatchers.forEach(w => w.dispose());
        propsWatchers = resolution.props.watchDirs.map(dir => {
            const watcher = vscode_1.workspace.createFileSystemWatcher(new vscode_1.RelativePattern(vscode_1.Uri.file(dir), '{fan,xeto}.props'));
            watcher.onDidCreate(refreshProps);
            watcher.onDidChange(refreshProps);
            watcher.onDidDelete(refreshProps);
            return watcher;
        });
    }
    watchProps();
    context.subscriptions.push(vscode_1.window.onDidChangeActiveTextEditor(editor => {
        const dir = projectDirectory(editor?.document);
        // Following a definition into an archive or external checkout should
        // retain the project that supplied that library.
        if (!dir || dir === activeDir || settings.externalPaths.some(root => {
            const relative = path.relative(root, dir);
            return relative === '' || (!path.isAbsolute(relative) && relative !== '..' && !relative.startsWith(`..${path.sep}`));
        })) {
            resolutionView.refresh();
            return;
        }
        activeDir = dir;
        refreshProps();
    }));
    context.subscriptions.push({ dispose: () => propsWatchers.forEach(w => w.dispose()) });
    context.subscriptions.push({ dispose: () => {
            watchersDisposed = true;
            if (reconcileTimer) {
                clearTimeout(reconcileTimer);
            }
            if (retryTimer) {
                clearTimeout(retryTimer);
            }
            reconcilePaths.clear();
            externalWatchers.forEach(watcher => watcher.dispose());
        } });
    context.subscriptions.push(vscode_1.workspace.onDidChangeConfiguration(event => {
        if (!event.affectsConfiguration('axonLsp')) {
            return;
        }
        const previousSettings = settings;
        resolution = readProjectResolution(activeDir);
        settings = resolution.settings;
        updateExternalWatchers();
        watchProps();
        resolutionView.refresh();
        if (!previousSettings.indexAllWorkspaceFolders && settings.indexAllWorkspaceFolders) {
            logWorkspaceIndexWarning(outputChannel, true);
        }
        void languageClient.sendNotification('workspace/didChangeConfiguration', {
            settings
        });
    }));
    context.subscriptions.push(vscode_1.workspace.onDidChangeWorkspaceFolders(() => {
        activeDir = projectDirectory(vscode_1.window.activeTextEditor?.document) ?? activeDir;
        resolution = readProjectResolution(activeDir);
        settings = resolution.settings;
        updateExternalWatchers();
        watchProps();
        resolutionView.refresh();
        void languageClient.sendNotification('workspace/didChangeConfiguration', { settings });
        logWorkspaceIndexWarning(outputChannel, settings.indexAllWorkspaceFolders);
    }));
    // 6. Register command to open external URLs in browser
    context.subscriptions.push(vscode_1.commands.registerCommand('extension.openExternal', (url) => {
        console.log('OpenExternal called with:', url);
        vscode_1.env.openExternal(vscode_1.Uri.parse(url));
    }));
}
function readServerSettings() {
    const config = vscode_1.workspace.getConfiguration('axonLsp');
    const workspaceRoot = vscode_1.workspace.workspaceFolders?.[0]?.uri.fsPath;
    return {
        externalPaths: normalizeConfiguredPaths(config.get('externalPaths', []), workspaceRoot),
        indexAllWorkspaceFolders: config.get('indexAllWorkspaceFolders', false),
        mode: config.get('mode', 'auto'),
        ignoreBundledXetoCache: config.get('ignoreBundledXetoCache', false),
        warnMissingArguments: config.get('warnMissingArguments', true)
    };
}
function readProjectResolution(activeDir) {
    const settings = readServerSettings();
    const configuredPaths = settings.externalPaths;
    const props = propsContext(settings.indexAllWorkspaceFolders, activeDir);
    settings.externalPaths = [...new Set([...configuredPaths, ...props.roots])];
    return { settings, configuredPaths, props };
}
function projectDirectory(active) {
    return active?.uri.scheme === 'file' && isAxonDocument(active) ? path.dirname(active.uri.fsPath) : undefined;
}
function propsContext(all, activeDir) {
    const folders = vscode_1.workspace.workspaceFolders ?? [];
    const dirs = (all ? folders : folders.slice(0, 1)).map(folder => folder.uri.fsPath);
    if (activeDir)
        dirs.unshift(activeDir);
    return (0, props_1.resolveProps)(dirs);
}
function logWorkspaceIndexWarning(outputChannel, enabled) {
    const count = vscode_1.workspace.workspaceFolders?.length ?? 0;
    if (enabled && count > 1) {
        outputChannel.appendLine(`Warning: indexing all ${count} workspace folders as local Axon sources; this may increase startup time and memory usage.`);
    }
}
function normalizeConfiguredPaths(paths, workspaceRoot) {
    return paths
        .map(value => value.trim())
        .filter(Boolean)
        .map(value => {
        if (path.isAbsolute(value) || !workspaceRoot) {
            return value;
        }
        return path.resolve(workspaceRoot, value);
    });
}
function resolveServerBinary(context) {
    const override = process.env.AXON_LSP_SERVER_PATH;
    if (override && fs.existsSync(override)) {
        return override;
    }
    const archMap = {
        x64: 'x64',
        arm64: 'arm64'
    };
    const platformMap = {
        linux: 'linux',
        darwin: 'darwin',
        win32: 'win32'
    };
    const arch = archMap[process.arch];
    const platform = platformMap[process.platform];
    if (!arch || !platform) {
        throw new Error(`Unsupported platform: ${process.platform}/${process.arch}`);
    }
    const executable = process.platform === 'win32'
        ? `axon-lsp-${platform}-${arch}.exe`
        : `axon-lsp-${platform}-${arch}`;
    const binaryPath = context.asAbsolutePath(path.join('bin', executable));
    if (!fs.existsSync(binaryPath)) {
        throw new Error(`server binary not found for ${process.platform}/${process.arch}: ${binaryPath}`);
    }
    return binaryPath;
}
function deactivate() {
    if (!client) {
        return undefined;
    }
    return client.stop();
}
//# sourceMappingURL=extension.js.map