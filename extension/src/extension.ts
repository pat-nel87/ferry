import * as vscode from "vscode";
import { SpikeProvider } from "./provider";
import { getChannel, log } from "./log";

export function activate(context: vscode.ExtensionContext): void {
  log("Ferry spike activated");

  // 'ferry-spike' must match contributes.languageModelChatProviders[].vendor.
  context.subscriptions.push(
    vscode.lm.registerLanguageModelChatProvider("ferry-spike", new SpikeProvider()),
  );

  context.subscriptions.push(
    vscode.commands.registerCommand("ferry-spike.showLog", () => {
      getChannel().show();
    }),
  );

  // Direct baseline: select the same Copilot model and stream a fixed prompt,
  // with no provider in the path. Gives the apples-to-apples TTFT number to
  // compare the provider-forwarded TTFT against for the overhead pass criterion.
  context.subscriptions.push(
    vscode.commands.registerCommand("ferry-spike.baseline", async () => {
      const prompt =
        "In one sentence, what is a ferry? Answer plainly, no preamble.";
      const tEntry = performance.now();
      const [copilot] = await vscode.lm.selectChatModels({ vendor: "copilot" });
      const tSelected = performance.now();
      if (!copilot) {
        void vscode.window.showErrorMessage(
          "Ferry Spike baseline: no Copilot model available.",
        );
        return;
      }
      try {
        const response = await copilot.sendRequest(
          [vscode.LanguageModelChatMessage.User(prompt)],
          { justification: "Ferry spike baseline measurement." },
          new vscode.CancellationTokenSource().token,
        );
        let firstAt = 0;
        let chars = 0;
        for await (const chunk of response.text) {
          if (firstAt === 0) {
            firstAt = performance.now();
          }
          chars += chunk.length;
        }
        const tEnd = performance.now();
        log(
          `BASELINE (direct)  model=${copilot.id} select=${(tSelected - tEntry).toFixed(0)}ms ` +
            `ttft_from_entry=${(firstAt - tEntry).toFixed(0)}ms total=${(tEnd - tEntry).toFixed(0)}ms chars=${chars}`,
        );
        getChannel().show();
      } catch (err) {
        log(`BASELINE ERROR: ${String(err)}`);
        void vscode.window.showErrorMessage(
          `Ferry Spike baseline failed: ${String(err)}`,
        );
      }
    }),
  );
}

export function deactivate(): void {
  // Registrations are disposed via context.subscriptions.
}
