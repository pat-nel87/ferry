import * as vscode from "vscode";

// Single output channel for the spike. All timing lines go here so the
// pass criteria (streaming, overhead, tool-call forwarding) can be read off
// a real run without a debugger attached.
let channel: vscode.OutputChannel | undefined;

export function getChannel(): vscode.OutputChannel {
  if (!channel) {
    channel = vscode.window.createOutputChannel("Ferry Spike");
  }
  return channel;
}

export function log(message: string): void {
  const ts = new Date().toISOString();
  getChannel().appendLine(`${ts}  ${message}`);
}
