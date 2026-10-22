const { test } = require('node:test');
const assert = require('node:assert/strict');
const Module = require('node:module');

test('Func scaffold previews without editing and requires explicit acceptance', async () => {
    class Position {
        constructor(line, character) { Object.assign(this, { line, character }); }
        isEqual(other) { return this.line === other.line && this.character === other.character; }
        translate(line, character) { return new Position(this.line + line, this.character + character); }
    }
    class Range { constructor(start, end) { Object.assign(this, { start, end }); } }
    let command, provider, inlineProvider;
    let previewEnabled = true;
    const document = {
        version: 1, languageId: 'xeto', uri: { scheme: 'file' },
        lineAt: () => ({ text: '  Foo: Func ', lineNumber: 0, range: { end: new Position(0, 12) } })
    };
    const selection = { active: new Position(0, 12), isEmpty: true, isEqual: other => other === selection };
    const inserts = [];
    const editor = { document, selection, selections: [selection], insertSnippet: async (...args) => inserts.push(args) };
    const disposable = { dispose() {} };
    const mock = {
        Position, Range, SnippetString: class { constructor(value) { this.value = value; } },
        CompletionItem: class {}, CompletionItemKind: { Snippet: 15 },
        InlineCompletionItem: class { constructor(insertText, range) { Object.assign(this, { insertText, range }); } },
        window: { activeTextEditor: editor },
        commands: { registerCommand: (_, fn) => { command = fn; return disposable; } },
        workspace: {
            onDidChangeTextDocument: () => { throw new Error('automatic insertion must not be registered'); },
            getConfiguration: () => ({ get: () => previewEnabled })
        },
        languages: {
            registerCompletionItemProvider: (_, p) => { provider = p; return disposable; },
            registerInlineCompletionItemProvider: (_, p) => { inlineProvider = p; return disposable; }
        }
    };
    const load = Module._load;
    let registerFuncScaffold;
    try {
        Module._load = function(name, ...args) { return name === 'vscode' ? mock : load.call(this, name, ...args); };
        ({ registerFuncScaffold } = require('./out/scaffold.js'));
    } finally { Module._load = load; }
    let eligible = async () => true;
    const subscriptions = [];
    registerFuncScaffold({ subscriptions }, (...args) => eligible(...args));
    const token = { isCancellationRequested: false };
    const preview = () => inlineProvider.provideInlineCompletionItems(document, selection.active, {}, token);
    const items = await preview();
    assert.equal(items.length, 1);
    assert.equal(inserts.length, 0, 'showing ghost text must not edit the file');
    assert.match(items[0].insertText.value, /^\{ \$\{1\}returns: \$\{2:Obj\?\}/);
    assert.match(items[0].insertText.value, /do\n    \$0\n/);
    previewEnabled = false;
    assert.deepEqual(await preview(), []);
    previewEnabled = true;
    token.isCancellationRequested = true;
    assert.deepEqual(await preview(), []);
    token.isCancellationRequested = false;
    eligible = async () => { document.version++; return true; };
    assert.deepEqual(await preview(), [], 'stale requests must not show previews');
    eligible = async () => false;
    assert.deepEqual(await preview(), [], 'ineligible contexts must not show previews');
    eligible = async () => true;
    editor.selections = [selection, selection];
    assert.deepEqual(await preview(), [], 'multiple cursors must not show previews');
    editor.selections = [selection];
    await command();
    assert.equal(inserts.length, 1);
    assert.match(inserts[0][0].value, /\$\{1\}returns: \$\{2:Obj\?\}/);
    assert.match(inserts[0][0].value, /do\n    \$0\n/);
    eligible = async () => { document.version++; return true; };
    await command();
    assert.equal(inserts.length, 1, 'stale response must not insert');
    eligible = async () => false;
    assert.deepEqual(await provider.provideCompletionItems(document, selection.active, token), []);
    eligible = async () => true;
    assert.equal((await provider.provideCompletionItems(document, selection.active, token)).length, 1, 'explicit completion remains available');
    assert.equal(inserts.length, 1, 'only explicit command edited the document');
    subscriptions[0].dispose();
    assert.deepEqual(await preview(), [], 'disposed providers must not return stale previews');
});
