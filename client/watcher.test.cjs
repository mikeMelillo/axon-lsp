const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const vm = require('node:vm');

function harness(props = () => ({ roots: [], watchDirs: [], files: [], rootSources: new Map() })) {
    let now = 100;
    let nextTimer = 0;
    const timers = new Map();
    const watchers = [];
    const notifications = [];
    const requests = [];
    const channels = new Map();
    const registeredCommands = new Map();
    const status = { visible: false, show() { this.visible = true; }, hide() { this.visible = false; }, dispose() {} };
    let onActiveEditor;
    const directories = new Set(['/work/root/output.xeto']);
    const uri = fsPath => ({ fsPath, scheme: 'file', toString: () => `file://${fsPath}` });
    const disposable = () => ({ dispose() {} });
    const context = { extensionMode: 2, subscriptions: [], asAbsolutePath: value => `/extension/${value}` };
    const vscode = {
        ExtensionMode: { Development: 2 },
        Uri: { file: uri },
        RelativePattern: class { constructor(base, pattern) { this.base = base; this.pattern = pattern; } },
        EventEmitter: class { event = () => {}; fire() {} dispose() {} },
        workspace: {
            workspaceFolders: [{ uri: uri('/work/root') }], textDocuments: [],
            getConfiguration: () => ({ get: (_, fallback) => fallback }),
            registerTextDocumentContentProvider: disposable,
            onDidChangeConfiguration: disposable, onDidChangeWorkspaceFolders: disposable,
            createFileSystemWatcher(pattern) {
                const listeners = {};
                const watcher = { pattern, listeners, disposed: false, dispose() { this.disposed = true; } };
                for (const event of ['Create', 'Change', 'Delete']) {
                    watcher[`onDid${event}`] = callback => {
                        listeners[event] = callback;
                        return { dispose: () => delete listeners[event] };
                    };
                }
                watchers.push(watcher);
                return watcher;
            }
        },
        StatusBarAlignment: { Right: 2 },
        window: {
            createStatusBarItem: () => status,
            createOutputChannel(name) {
                const channel = { lines: [], appendLine(line) { this.lines.push(line); }, clear() { this.lines.length = 0; }, show() {}, dispose() {} };
                channels.set(name, channel);
                return channel;
            },
            onDidChangeActiveTextEditor(listener) { onActiveEditor = listener; return disposable(); }
        },
        commands: { registerCommand(name, callback) { registeredCommands.set(name, callback); return disposable(); } }, env: {}
    };
    const exports = {};
    vm.runInNewContext(readFileSync(path.join(__dirname, 'out/extension.js'), 'utf8'), {
        exports, process: { env: {}, arch: 'x64', platform: 'linux' }, console,
        Date: { now: () => now },
        setTimeout(callback, delay) { const id = ++nextTimer; timers.set(id, { callback, at: now + delay }); return id; },
        clearTimeout: id => timers.delete(id),
        require(name) {
            if (name === 'vscode') return vscode;
            if (name === 'path') return path;
            // Authoring behavior has its own scaffold.test.cjs harness.
            if (name === './scaffold') return { registerFuncScaffold() {} };
            if (name === './props') return { resolveProps: props };
            if (name === './resolution') {
                const exports = {};
                vm.runInNewContext(readFileSync(path.join(__dirname, 'out/resolution.js'), 'utf8'), {
                    exports, require: module => module === 'vscode' ? vscode : require(module)
                });
                return exports;
            }
            if (name === 'fs') return { existsSync: () => true, statSync: value => ({ isDirectory: () => directories.has(value) }) };
            if (name === 'vscode-languageclient/node') return {
                TransportKind: { stdio: 0 },
                LanguageClient: class {
                    onNotification() {} start() { return Promise.resolve(); }
                    sendNotification(method, params) { notifications.push({ method, params }); return Promise.resolve(); }
                    sendRequest(method, params) {
                        requests.push({ method, params });
                        return Promise.resolve({
                            workspaceRoots: ['/work/root'], externalRoots: ['/deps/src/xeto'], bundled: true,
                            library: 'ph.points',
                            candidates: [{ kind: 'Workspace source', location: '/work/root/ph.points' }]
                        });
                    }
                }
            };
            throw new Error(`unexpected module ${name}`);
        }
    });
    exports.activate(context);
    return {
        watchers, notifications, timers, requests, status, channels,
        command: name => registeredCommands.get(name)(),
        edit(path, languageId, scheme = 'file') {
            const editor = path ? { document: { languageId, uri: { ...uri(path), path, scheme, toString: () => `${scheme}:${path}` } } } : undefined;
            vscode.window.activeTextEditor = editor;
            onActiveEditor?.(editor);
        },
        event: (kind, value) => watchers[1].listeners[kind](uri(value)),
        dispose: () => context.subscriptions.forEach(value => value.dispose()),
        async advance(duration) {
            const end = now + duration;
            while (true) {
                const next = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
                if (!next || next[1].at > end) break;
                now = next[1].at;
                timers.delete(next[0]);
                next[1].callback();
                // Drain cross-realm awaits, including a queued batch's first send.
                for (let i = 0; i < 30; i++) await Promise.resolve();
            }
            now = end;
        }
    };
}

test('resolution status retains the project when viewing an archive and shows the server winner', async () => {
    const h = harness(dirs => {
        if (dirs[0] !== '/work/root/project') return { roots: [], watchDirs: [], files: [], rootSources: new Map() };
        const props = '/work/root/project/xeto.props';
        return { roots: ['/deps/src/xeto'], watchDirs: [], files: [props], rootSources: new Map([['/deps/src/xeto', props]]) };
    });
    assert.equal(h.status.visible, false);
    h.edit('/work/root/project/edit.xeto', 'xeto');
    assert.match(h.status.text, /Xeto: xeto\.props/);
    h.edit('/xetolib/test/ph.points/air.xeto', 'xeto', 'axon-ext');
    assert.match(h.status.text, /Xeto: xeto\.props/);
    await h.command('axonLsp.showResolution');
    const request = h.requests[0];
    assert.equal(request.method, 'axonLsp/resolutionContext');
    assert.equal(request.params.textDocument.uri, 'axon-ext:/xetolib/test/ph.points/air.xeto');
    const summary = h.channels.get('Xeto Resolution').lines.join('\n');
    assert.match(summary, /Project context: \/work\/root\/project/);
    assert.match(summary, /Selected library copy: Workspace source: \/work\/root\/ph\.points/);
    assert.match(summary, /Props: \/deps\/src\/xeto \(from \/work\/root\/project\/xeto\.props\)/);
    h.edit('/work/root/notes.md', 'markdown');
    assert.equal(h.status.visible, false);
    h.dispose();
});

test('fresh events cannot restart detached retries or retain old paths', async () => {
    const h = harness();
    h.event('Change', '/work/root/first.xetolib');
    await h.advance(250);
    h.event('Change', '/work/root/second.xetolib');
    await h.advance(5000);
    const reconciles = h.notifications.filter(value => value.method === 'axonLsp/reconcileSources');
    assert.deepEqual(reconciles.map(value => Array.from(value.params.uris)), [
        ...Array(3).fill(['file:///work/root/first.xetolib']),
        ...Array(3).fill(['file:///work/root/second.xetolib'])
    ]);
    assert.equal(h.timers.size, 0);
});

test('regular creates are ignored, unknown deletes have no retries, directories do', async () => {
    const h = harness();
    h.event('Create', '/work/root/.git/index.lock');
    h.event('Create', '/work/root/output.json');
    await h.advance(500);
    assert.equal(h.notifications.length, 0);
    h.event('Delete', '/work/root/output.log');
    await h.advance(3000);
    assert.equal(h.notifications.length, 1);
    h.event('Create', '/work/root/output.xeto');
    await h.advance(3000);
    assert.equal(h.notifications.length, 4);
    assert.ok(h.notifications.every(value => value.method === 'axonLsp/reconcileSources'));
});

test('continuous events cannot defer the first flush beyond the debounce cap', async () => {
    const h = harness();
    for (let i = 0; i < 10; i++) {
        h.event('Change', '/work/root/library.xetolib');
        await h.advance(100);
    }
    assert.equal(h.notifications.length, 1);
    await h.advance(3000);
    assert.equal(h.notifications.length, 3);
    assert.equal(h.timers.size, 0);
});

test('watch patterns are bounded and parent events and timer disposal work', async () => {
    const h = harness();
    const pattern = h.watchers[1].pattern;
    assert.equal(pattern.base.fsPath, '/');
    assert.ok(pattern.pattern.includes('work,'));
    assert.ok(pattern.pattern.includes('work/root/*/*/*/*/*'));
    assert.ok(!pattern.pattern.includes('**'));
    h.event('Delete', '/work');
    await h.advance(250);
    assert.deepEqual(Array.from(h.notifications[0].params.uris), ['file:///work']);
    h.event('Change', '/work/root/first.xetolib');
    await h.advance(250);
    h.event('Change', '/work/root/second.xetolib');
    h.dispose();
    assert.equal(h.timers.size, 0);
    assert.ok(h.watchers.every(watcher => watcher.disposed));
    const count = h.notifications.length;
    await h.advance(5000);
    assert.equal(h.notifications.length, count);
});
