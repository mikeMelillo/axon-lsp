import * as fs from 'fs';
import * as path from 'path';

export interface PropsContext {
    roots: string[];
    watchDirs: string[];
    files: string[];
    rootSources: Map<string, string>;
}

// Xeto checks for xeto.props along the ancestor chain before trying fan.props.
// These files are data: read only the first literal path= entry.
export function resolveProps(startDirs: string[]): PropsContext {
    const rootSources = new Map<string, string>();
    const files = new Set<string>();
    const watchDirs = new Set<string>();
    for (const start of new Set(startDirs)) {
        let selected: string | undefined;
        for (const name of ['xeto.props', 'fan.props']) {
            for (let dir = path.resolve(start); ; dir = path.dirname(dir)) {
                watchDirs.add(dir);
                const candidate = path.join(dir, name);
                try {
                    if (fs.statSync(candidate, { throwIfNoEntry: false })?.isFile()) {
                        selected = candidate;
                        break;
                    }
                } catch {
                    // An inaccessible ancestor need not prevent a usable fallback.
                }
                if (path.dirname(dir) === dir) break;
            }
            if (selected) break;
        }
        if (!selected) continue;
        const workDir = path.dirname(selected);
        let content: string;
        try {
            content = fs.readFileSync(selected, 'utf8');
        } catch {
            continue;
        }
        files.add(selected);
        const line = content.split(/\r?\n/).map(s => s.trim()).find(s => s.startsWith('path='));
        const entries = line?.slice(5).split(';').map(s => s.trim()).filter(Boolean) ?? [];
        for (const entry of [workDir, ...entries]) {
            const base = path.resolve(workDir, entry);
            for (const kind of ['src', 'lib']) {
                const root = path.join(base, kind, 'xeto');
                if (!rootSources.has(root)) rootSources.set(root, selected);
            }
        }
    }
    return { roots: [...rootSources.keys()], watchDirs: [...watchDirs], files: [...files], rootSources };
}
