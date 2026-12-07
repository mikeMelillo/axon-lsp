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
exports.resolveProps = resolveProps;
const fs = __importStar(require("fs"));
const path = __importStar(require("path"));
// Xeto checks for xeto.props along the ancestor chain before trying fan.props.
// These files are data: read only the first literal path= entry.
function resolveProps(startDirs) {
    const rootSources = new Map();
    const files = new Set();
    const watchDirs = new Set();
    for (const start of new Set(startDirs)) {
        let selected;
        for (const name of ['xeto.props', 'fan.props']) {
            for (let dir = path.resolve(start);; dir = path.dirname(dir)) {
                watchDirs.add(dir);
                const candidate = path.join(dir, name);
                try {
                    if (fs.statSync(candidate, { throwIfNoEntry: false })?.isFile()) {
                        selected = candidate;
                        break;
                    }
                }
                catch {
                    // An inaccessible ancestor need not prevent a usable fallback.
                }
                if (path.dirname(dir) === dir)
                    break;
            }
            if (selected)
                break;
        }
        if (!selected)
            continue;
        const workDir = path.dirname(selected);
        let content;
        try {
            content = fs.readFileSync(selected, 'utf8');
        }
        catch {
            continue;
        }
        files.add(selected);
        const line = content.split(/\r?\n/).map(s => s.trim()).find(s => s.startsWith('path='));
        const entries = line?.slice(5).split(';').map(s => s.trim()).filter(Boolean) ?? [];
        for (const entry of [workDir, ...entries]) {
            const base = path.resolve(workDir, entry);
            for (const kind of ['src', 'lib']) {
                const root = path.join(base, kind, 'xeto');
                if (!rootSources.has(root))
                    rootSources.set(root, selected);
            }
        }
    }
    return { roots: [...rootSources.keys()], watchDirs: [...watchDirs], files: [...files], rootSources };
}
//# sourceMappingURL=props.js.map