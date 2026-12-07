const assert = require('node:assert/strict');
const { test } = require('node:test');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { resolveProps } = require('./out/props');

test('nested projects prefer xeto.props, resolve ordered relative paths and fall back on deletion', t => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'axon-props-'));
    t.after(() => fs.rmSync(root, { recursive: true, force: true }));
    const nested = path.join(root, 'project');
    fs.mkdirSync(nested);
    fs.writeFileSync(path.join(nested, 'fan.props'), 'path=../fan-only');
    fs.writeFileSync(path.join(root, 'xeto.props'), '// comment\npath=one;two;one\npath=ignored');
    const context = resolveProps([nested]);
    assert.deepEqual(context.roots, [root, path.join(root, 'one'), path.join(root, 'two')]
        .flatMap(base => [path.join(base, 'src/xeto'), path.join(base, 'lib/xeto')]));
    assert.ok(context.watchDirs.includes(nested));
    assert.deepEqual(context.files, [path.join(root, 'xeto.props')]);
    assert.equal(context.rootSources.get(path.join(root, 'one/src/xeto')), context.files[0]);
    fs.unlinkSync(path.join(root, 'xeto.props'));
    assert.ok(resolveProps([nested]).roots.includes(path.join(root, 'fan-only/src/xeto')));
});
