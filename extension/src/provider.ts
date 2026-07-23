import * as vscode from "vscode";
import { log } from "./log";

// The one undocumented behavior M0 exists to verify: can this provider call
// vscode.lm.selectChatModels + sendRequest against Copilot from inside its own
// provideLanguageModelChatResponse handler, stream the result back out, and
// survive agent-mode tool-call round trips?
//
// Reentrancy guard: we only ever select vendor 'copilot'. Our own vendor is
// 'ferry-spike', so a forwarded request can never route back into this provider.
const COPILOT_SELECTOR: vscode.LanguageModelChatSelector = { vendor: "copilot" };

export class SpikeProvider implements vscode.LanguageModelChatProvider {
  // Show a single, non-looping consent notification the first time Copilot
  // reports NoPermissions, then let the user retry after consenting.
  private consentNotified = false;

  provideLanguageModelChatInformation(
    _options: { readonly silent: boolean },
    _token: vscode.CancellationToken,
  ): vscode.ProviderResult<vscode.LanguageModelChatInformation[]> {
    return [
      {
        id: "spike-passthrough",
        name: "Ferry Spike (passthrough)",
        family: "ferry-spike",
        version: "0.0.1",
        // Mirror a large Copilot window so the picker does not truncate.
        maxInputTokens: 128000,
        maxOutputTokens: 16384,
        // toolCalling must be advertised or agent mode will not exercise tools
        // through this model.
        capabilities: { toolCalling: true, imageInput: false },
      },
    ];
  }

  async provideLanguageModelChatResponse(
    _model: vscode.LanguageModelChatInformation,
    messages: readonly vscode.LanguageModelChatRequestMessage[],
    options: vscode.ProvideLanguageModelChatResponseOptions,
    progress: vscode.Progress<vscode.LanguageModelResponsePart>,
    token: vscode.CancellationToken,
  ): Promise<void> {
    const tEntry = performance.now();
    const toolCount = options.tools?.length ?? 0;

    const [copilot] = await vscode.lm.selectChatModels(COPILOT_SELECTOR);
    const tSelected = performance.now();
    if (!copilot) {
      const msg =
        "No Copilot model available. Ensure GitHub Copilot Chat is installed and signed in.";
      log(`ERROR ${msg}`);
      progress.report(new vscode.LanguageModelTextPart(msg));
      return;
    }

    // Rebuild inbound provider messages into sendRequest messages. Content
    // arrays pass through verbatim, which preserves tool-call and tool-result
    // parts and lets an agent-mode tool loop survive the forwarding.
    //
    // Role handling stays on stable API: Copilot hands us a System-role message
    // (its own prompt), but re-sending a System role via sendRequest requires
    // the proposed 'languageModelSystem' API, and any proposed API blocks
    // Marketplace publishing. So we demote anything that is not an Assistant
    // message to User, which keeps the request on stable, publishable API. This
    // is the M2 mitigation (a) validated early; behavioral impact is noted in
    // the spike report.
    let systemDemoted = 0;
    const forwarded = messages.map((m) => {
      const content = m.content as (
        | vscode.LanguageModelTextPart
        | vscode.LanguageModelToolResultPart
        | vscode.LanguageModelToolCallPart
      )[];
      if (m.role === vscode.LanguageModelChatMessageRole.Assistant) {
        return new vscode.LanguageModelChatMessage(m.role, content, m.name);
      }
      if (m.role !== vscode.LanguageModelChatMessageRole.User) {
        systemDemoted++;
      }
      return new vscode.LanguageModelChatMessage(
        vscode.LanguageModelChatMessageRole.User,
        content,
        m.name,
      );
    });

    let firstPartAt = 0;
    let textParts = 0;
    let toolCallParts = 0;

    try {
      const tBeforeSend = performance.now();
      const response = await copilot.sendRequest(
        forwarded,
        {
          // Copy into a mutable array; sendRequest wants a non-readonly slice.
          tools: options.tools ? [...options.tools] : undefined,
          toolMode: options.toolMode,
          justification: "Ferry spike: forwarding to Copilot to verify reentrancy.",
        },
        token,
      );

      for await (const part of response.stream) {
        if (firstPartAt === 0) {
          firstPartAt = performance.now();
        }
        if (part instanceof vscode.LanguageModelTextPart) {
          textParts++;
          progress.report(part);
        } else if (part instanceof vscode.LanguageModelToolCallPart) {
          toolCallParts++;
          progress.report(part);
        } else {
          // Forward anything else (data parts) unchanged.
          progress.report(part as vscode.LanguageModelResponsePart);
        }
      }

      const tEnd = performance.now();
      const selectMs = (tSelected - tEntry).toFixed(0);
      const preDispatchMs = (tBeforeSend - tEntry).toFixed(0);
      const ttftMs =
        firstPartAt > 0 ? (firstPartAt - tEntry).toFixed(0) : "n/a";
      const totalMs = (tEnd - tEntry).toFixed(0);
      log(
        `request done  select=${selectMs}ms pre_dispatch_overhead=${preDispatchMs}ms ` +
          `ttft_from_entry=${ttftMs}ms total=${totalMs}ms  ` +
          `msgs_in=${messages.length} system_demoted=${systemDemoted} tools_offered=${toolCount} ` +
          `text_parts=${textParts} tool_call_parts=${toolCallParts}`,
      );
    } catch (err) {
      if (
        err instanceof vscode.LanguageModelError &&
        err.code === vscode.LanguageModelError.NoPermissions.name
      ) {
        log(`consent required: ${err.message}`);
        if (!this.consentNotified) {
          this.consentNotified = true;
          void vscode.window.showWarningMessage(
            "Ferry Spike needs your consent to use Copilot models. Approve the prompt, then send your message again.",
          );
        }
        progress.report(
          new vscode.LanguageModelTextPart(
            "Consent to use Copilot was not granted yet. Approve the prompt and retry.",
          ),
        );
        return;
      }
      log(`ERROR sendRequest failed: ${String(err)}`);
      throw err;
    }
  }

  async provideTokenCount(
    _model: vscode.LanguageModelChatInformation,
    text: string | vscode.LanguageModelChatRequestMessage,
    token: vscode.CancellationToken,
  ): Promise<number> {
    const [copilot] = await vscode.lm.selectChatModels(COPILOT_SELECTOR);
    if (copilot) {
      const countable =
        typeof text === "string"
          ? text
          : new vscode.LanguageModelChatMessage(
              text.role,
              text.content as (
                | vscode.LanguageModelTextPart
                | vscode.LanguageModelToolResultPart
                | vscode.LanguageModelToolCallPart
              )[],
              text.name,
            );
      return copilot.countTokens(countable, token);
    }
    // Crude fallback so the picker still works with Copilot absent.
    const s = typeof text === "string" ? text : "";
    return Math.ceil(s.length / 4);
  }
}
