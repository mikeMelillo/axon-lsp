const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { test } = require('node:test');
const tm = require('vscode-textmate');
const onig = require('vscode-oniguruma');

test('TextMate retains host and embedded scopes across lines', async () => {
    await onig.loadWASM(fs.readFileSync(require.resolve('vscode-oniguruma/release/onig.wasm')));
    const registry = new tm.Registry({
        onigLib: Promise.resolve({
            createOnigScanner: values => new onig.OnigScanner(values),
            createOnigString: value => new onig.OnigString(value)
        }),
        loadGrammar: async scope => {
            const lang = { 'source.axon': 'axon', 'source.xeto': 'xeto', 'source.trio': 'trio' }[scope];
            if (!lang) return null;
            const file = path.join(__dirname, `../syntaxes/${lang}.tmLanguage.json`);
            return tm.parseRawGrammar(fs.readFileSync(file, 'utf8'), file);
        }
    });
    let grammar = await registry.loadGrammar('source.xeto');
    let stack = tm.INITIAL;
    function line(text, checks) {
        const result = grammar.tokenizeLine(text, stack);
        stack = result.ruleStack;
        for (const [word, scope] of Object.entries(checks)) {
            const at = text.indexOf(word);
            const token = result.tokens.find(t => t.startIndex <= at && at < t.endIndex);
            assert.ok(token?.scopes.includes(scope), `${word}: ${token?.scopes}`);
        }
    }
    line('ph.points::DuctAirFlowSp {', { 'ph.points': 'entity.name.namespace.xeto', DuctAirFlowSp: 'support.type.xeto' });
    line('  dis: "axon:---" // [sys::Dict]', { axon: 'string.quoted.double.xeto', '[sys': 'markup.underline.link.xeto' });
    line('  run: Func <axon:----', { run: 'entity.name.function.xeto', axon: 'keyword.control.heredoc.xeto', '----': 'keyword.control.heredoc.begin.xeto' });
    line('    moves.each(m => if (na) 20°C)', { each: 'entity.name.function.axon', 'm =>': 'variable.parameter.axon', na: 'variable.other.axon', '°C': 'support.type.unit.axon' });
    line('    x and y or (not z) & a | b', { and: 'keyword.control.logical.axon', or: 'keyword.control.logical.axon', not: 'keyword.control.logical.axon', '&': 'keyword.control.operator.axon', '|': 'keyword.control.operator.axon' });
    line('    "---->"', { '----': 'string.quoted.double.axon' });
    line('  ----> { returns: Str }', { '----': 'keyword.control.heredoc.end.xeto', returns: 'variable.other.property.xeto' });
    line('  text: "unfinished', {});
    line('  unit: Unit "cfm"', { unit: 'variable.other.property.xeto' });
    grammar = await registry.loadGrammar('source.trio');
    stack = tm.INITIAL;
    line('name: doStuff', { name: 'variable.other.property.trio', doStuff: 'entity.name.function.trio' });
    line('navName: "Navigation // label"', { 'Navigation': 'entity.name.function.trio', '// label': 'entity.name.function.trio' });
    line('dis: Display name', { 'Display name': 'entity.name.function.trio' });
    line('doc: "read()"', { read: 'string.documentation.trio' });
    line('  More detail', { More: 'string.documentation.trio' });
    line('help: Some help // a comment', { 'Some help': 'string.documentation.trio', 'a comment': 'comment.line.double-slash.trio' });
    line('custom: https://example.org', { 'https://': 'string.documentation.trio' });
    line('// only a comment', { 'only a comment': 'comment.line.double-slash.trio' });
    line('src:', {});
    line('  (na) => read(na)', { na: 'variable.other.axon', read: 'entity.name.function.axon' });
    line('---', { '---': 'punctuation.separator.record.trio' });
    line('name: nextRecord', { nextRecord: 'entity.name.function.trio' });
    registry.dispose();
});
