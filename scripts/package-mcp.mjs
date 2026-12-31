import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));
const { version } = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8'));
const destination = path.join(root, 'build', 'mcp', version);
mkdirSync(destination, { recursive: true });
const checksums = [];
if (process.argv.includes('--include-vsix')) {
  const vsix = `axon-lsp-${version}.vsix`;
  const contents = readFileSync(path.join(root, 'build', vsix));
  writeFileSync(path.join(destination, vsix), contents);
  checksums.push(`${createHash('sha256').update(contents).digest('hex')}  ${vsix}`);
}
for (const platform of ['linux', 'darwin', 'win32']) {
  for (const arch of ['x64', 'arm64']) {
    const target = `${platform}-${arch}`;
    const binary = `bin/axon-lsp-${target}${platform === 'win32' ? '.exe' : ''}`;
    const archive = `axon-lsp-${version}-mcp-${target}.tar.gz`;
    const output = path.join(destination, archive);
    const result = spawnSync('tar', ['-czf', output, binary, 'bin/THIRD_PARTY_GO_LICENSES.txt',
      'README.md', 'LICENSE', 'THIRD_PARTY_NOTICES.md'], { cwd: root, stdio: 'inherit' });
    if (result.status !== 0) {
      if (result.error) console.error(result.error.message);
      process.exit(result.status ?? 1);
    }
    checksums.push(`${createHash('sha256').update(readFileSync(output)).digest('hex')}  ${archive}`);
  }
}
writeFileSync(path.join(destination, 'SHA256SUMS'), `${checksums.join('\n')}\n`);
console.log(`Standalone MCP archives and checksums: ${destination}`);
