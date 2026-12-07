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
exports.createResolutionView = createResolutionView;
const path = __importStar(require("path"));
const vscode_1 = require("vscode");
function createResolutionView(extension, projectContext, readResolution) {
    const item = vscode_1.window.createStatusBarItem('axonLsp.xetoResolution', vscode_1.StatusBarAlignment.Right, 50);
    item.name = 'Xeto Resolution';
    item.command = 'axonLsp.showResolution';
    item.tooltip = 'Show Xeto library resolution for the active file';
    extension.subscriptions.push(item);
    let output;
    return {
        refresh() {
            const { document, configuredPaths, props, hasWorkspace, bundled } = projectContext();
            if (!document) {
                item.hide();
                return;
            }
            const label = props.files.length ? path.basename(props.files[0])
                : configuredPaths.length ? 'configured paths'
                    : hasWorkspace ? 'workspace'
                        : bundled ? 'bundled only' : 'open file';
            item.text = `$(list-tree) Xeto: ${label}`;
            item.show();
        },
        async show() {
            const project = projectContext();
            if (!project.document) {
                void vscode_1.window.showInformationMessage('Open an Axon, Trio, or Xeto source file to view its resolution.');
                return;
            }
            try {
                const snapshot = await readResolution(project.document);
                if (!snapshot) {
                    void vscode_1.window.showInformationMessage('Xeto library resolution is not available yet.');
                    return;
                }
                if (!output) {
                    output = vscode_1.window.createOutputChannel('Xeto Resolution');
                    extension.subscriptions.push(output);
                }
                output.clear();
                for (const line of resolutionLines(project.document, project, snapshot))
                    output.appendLine(line);
                output.show(true);
            }
            catch (err) {
                const message = err instanceof Error ? err.message : String(err);
                void vscode_1.window.showWarningMessage(`Could not read Xeto resolution: ${message}`);
            }
        }
    };
}
function resolutionLines(document, project, snapshot) {
    const uri = document.uri;
    const lines = [`File: ${uri.scheme === 'file' ? uri.fsPath : uri.toString()}`];
    if (project.directory)
        lines.push(`Project context: ${project.directory}`);
    lines.push(`Owning library: ${snapshot.library ?? '(none indexed)'}`);
    const describe = (provider) => `${provider.kind}: ${provider.location}${provider.version ? ` (${provider.version})` : ''}`;
    if (snapshot.current)
        lines.push(`File provider: ${describe(snapshot.current)}`);
    const candidates = snapshot.candidates ?? [];
    if (candidates.length === 1) {
        lines.push(`Selected library copy: ${describe(candidates[0])}`);
    }
    else if (candidates.length > 1) {
        lines.push('No unique library winner: equal-priority copies');
        for (const provider of candidates)
            lines.push(`  ${describe(provider)}`);
    }
    lines.push('', 'Xeto library search order:');
    if (snapshot.workspaceRoots.length) {
        lines.push('  Workspace roots (editable sources before archives):');
        for (const workspace of snapshot.workspaceRoots)
            lines.push(`    ${workspace}`);
    }
    const configured = new Set(project.configuredPaths.map(root => path.resolve(root)));
    for (const root of snapshot.externalRoots) {
        const props = configured.has(root) ? undefined : project.props.rootSources.get(root);
        lines.push(props ? `  Props: ${root} (from ${props})` : `  Configured: ${root}`);
    }
    lines.push(`  Bundled libraries: ${snapshot.bundled ? 'enabled' : 'disabled'}`);
    if (project.props.files.length) {
        lines.push('', 'Props files:');
        for (const file of project.props.files)
            lines.push(`  ${file}`);
    }
    return lines;
}
//# sourceMappingURL=resolution.js.map