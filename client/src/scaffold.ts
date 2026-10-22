import * as vscode from 'vscode';

export function registerFuncScaffold(context: vscode.ExtensionContext, eligible: (document: vscode.TextDocument, position: vscode.Position) => Promise<boolean>): void {
    let inserting = false;
    let disposed = false;
    context.subscriptions.push({ dispose: () => { disposed = true; } });
    const header = /^\s*[A-Za-z_][A-Za-z0-9_]*\s*:\s*Func\s*$/;
    const snippet = (leadingSpace = true) => new vscode.SnippetString(`${leadingSpace ? ' ' : ''}{ \${1}returns: \${2:Obj?}\n  <axon:---\n  do\n    $0\n  end\n  --->\n}`);
    function activeEditor(document: vscode.TextDocument, position: vscode.Position): vscode.TextEditor | undefined {
        const editor = vscode.window.activeTextEditor;
        if (disposed || inserting || !editor || editor.document !== document || editor.selections.length !== 1 || !editor.selection.isEmpty || !editor.selection.active.isEqual(position) || document.uri.scheme !== 'file' || document.languageId !== 'xeto') { return undefined; }
        const line = document.lineAt(position.line);
        if (position.character !== line.text.length || !header.test(line.text)) { return undefined; }
        return editor;
    }
    async function expand(editor: vscode.TextEditor, position: vscode.Position, end: vscode.Position): Promise<void> {
        const document = editor.document;
        const version = document.version;
        const selection = editor.selection;
        if (disposed || inserting || editor.selections.length !== 1 || !selection.isEmpty || document.uri.scheme !== 'file' || document.languageId !== 'xeto') { return; }
        if (!header.test(document.lineAt(position.line).text)) { return; }
        if (!await eligible(document, position) || disposed || document.version !== version || vscode.window.activeTextEditor !== editor || !editor.selection.isEqual(selection)) { return; }
        inserting = true;
        try { await editor.insertSnippet(snippet(), new vscode.Range(position, end)); }
        finally { inserting = false; }
    }
    context.subscriptions.push(vscode.commands.registerCommand('axonLsp.insertFuncBlock', async () => {
        const editor = vscode.window.activeTextEditor;
        if (!editor) { return; }
        const line = editor.document.lineAt(editor.selection.active.line);
        const start = new vscode.Position(line.lineNumber, line.text.trimEnd().length);
        await expand(editor, start, line.range.end);
    }));
    context.subscriptions.push(vscode.languages.registerInlineCompletionItemProvider('xeto', {
        async provideInlineCompletionItems(document, position, _context, token) {
            if (token.isCancellationRequested || !vscode.workspace.getConfiguration('axonLsp', document.uri).get('funcBlockPreview', true)) { return []; }
            const editor = activeEditor(document, position);
            if (!editor) { return []; }
            const version = document.version;
            if (!await eligible(document, position) || token.isCancellationRequested || document.version !== version || activeEditor(document, position) !== editor) { return []; }
            // Returning a snippet provides native ghost text and tab stops on
            // acceptance. The provider itself never changes the document.
            const leadingSpace = !/\s$/.test(document.lineAt(position.line).text);
            return [new vscode.InlineCompletionItem(snippet(leadingSpace), new vscode.Range(position, position))];
        }
    }));
    context.subscriptions.push(vscode.languages.registerCompletionItemProvider('xeto', {
        async provideCompletionItems(document, position, token) {
            const version = document.version;
            if (!activeEditor(document, position) || !await eligible(document, position) || token.isCancellationRequested || document.version !== version || !activeEditor(document, position)) { return []; }
            const item = new vscode.CompletionItem('Func block', vscode.CompletionItemKind.Snippet);
            item.insertText = snippet(!/\s$/.test(document.lineAt(position.line).text));
            item.range = new vscode.Range(position, position);
            item.filterText = 'Func';
            return [item];
        }
    }, ' '));
}
