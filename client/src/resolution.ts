import * as path from 'path';
import { ExtensionContext, OutputChannel, StatusBarAlignment, TextDocument, window } from 'vscode';
import { PropsContext } from './props';

interface Provider {
    kind: string;
    location: string;
    version?: string;
}

export interface ResolutionContext {
    workspaceRoots: string[];
    externalRoots: string[];
    bundled: boolean;
    library?: string;
    current?: Provider;
    candidates?: Provider[];
}

interface ProjectContext {
    document: TextDocument | undefined;
    directory: string | undefined;
    configuredPaths: string[];
    props: PropsContext;
    hasWorkspace: boolean;
    bundled: boolean;
}

export function createResolutionView(
    extension: ExtensionContext,
    projectContext: () => ProjectContext,
    readResolution: (document: TextDocument) => Promise<ResolutionContext | null>
) {
    const item = window.createStatusBarItem('axonLsp.xetoResolution', StatusBarAlignment.Right, 50);
    item.name = 'Xeto Resolution';
    item.command = 'axonLsp.showResolution';
    item.tooltip = 'Show Xeto library resolution for the active file';
    extension.subscriptions.push(item);
    let output: OutputChannel | undefined;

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
                void window.showInformationMessage('Open an Axon, Trio, or Xeto source file to view its resolution.');
                return;
            }
            try {
                const snapshot = await readResolution(project.document);
                if (!snapshot) {
                    void window.showInformationMessage('Xeto library resolution is not available yet.');
                    return;
                }
                if (!output) {
                    output = window.createOutputChannel('Xeto Resolution');
                    extension.subscriptions.push(output);
                }
                output.clear();
                for (const line of resolutionLines(project.document, project, snapshot)) output.appendLine(line);
                output.show(true);
            } catch (err) {
                const message = err instanceof Error ? err.message : String(err);
                void window.showWarningMessage(`Could not read Xeto resolution: ${message}`);
            }
        }
    };
}

function resolutionLines(document: TextDocument, project: ProjectContext, snapshot: ResolutionContext): string[] {
    const uri = document.uri;
    const lines = [`File: ${uri.scheme === 'file' ? uri.fsPath : uri.toString()}`];
    if (project.directory) lines.push(`Project context: ${project.directory}`);
    lines.push(`Owning library: ${snapshot.library ?? '(none indexed)'}`);
    const describe = (provider: Provider) =>
        `${provider.kind}: ${provider.location}${provider.version ? ` (${provider.version})` : ''}`;
    if (snapshot.current) lines.push(`File provider: ${describe(snapshot.current)}`);
    const candidates = snapshot.candidates ?? [];
    if (candidates.length === 1) {
        lines.push(`Selected library copy: ${describe(candidates[0])}`);
    } else if (candidates.length > 1) {
        lines.push('No unique library winner: equal-priority copies');
        for (const provider of candidates) lines.push(`  ${describe(provider)}`);
    }
    lines.push('', 'Xeto library search order:');
    if (snapshot.workspaceRoots.length) {
        lines.push('  Workspace roots (editable sources before archives):');
        for (const workspace of snapshot.workspaceRoots) lines.push(`    ${workspace}`);
    }
    const configured = new Set(project.configuredPaths.map(root => path.resolve(root)));
    for (const root of snapshot.externalRoots) {
        const props = configured.has(root) ? undefined : project.props.rootSources.get(root);
        lines.push(props ? `  Props: ${root} (from ${props})` : `  Configured: ${root}`);
    }
    lines.push(`  Bundled libraries: ${snapshot.bundled ? 'enabled' : 'disabled'}`);
    if (project.props.files.length) {
        lines.push('', 'Props files:');
        for (const file of project.props.files) lines.push(`  ${file}`);
    }
    return lines;
}
