# M0 Spike Report: LanguageModelChatProvider reentrancy

**Status:** PASS (all criteria met on live Copilot; interactive run 2026-07-23)
**Date started:** 2026-07-23
**VS Code:** 1.128.0 (darwin/arm64), Node 26.3.0

## Question under test

Can a `LanguageModelChatProvider` implementation call `vscode.lm.selectChatModels`
and `sendRequest` against Copilot's models from inside its own
`provideLanguageModelChatResponse` handler, and stream the result back out,
including surviving agent-mode tool-call round trips?

## Part 1: API verification (RESOLVED)

The provider API is **stable, not proposed**, as of the VS Code shipping at
implementation time (engine `^1.104`; this machine runs 1.128.0).

- Registration: `vscode.lm.registerLanguageModelChatProvider(vendor, provider)`.
- Manifest contribution point: `contributes.languageModelChatProviders`, with
  `vendor` and `displayName`. Per-model fields (`id`, `family`, `name`, token
  limits, capabilities) are returned at runtime, not declared in the manifest.
- Interface `LanguageModelChatProvider` requires three methods:
  `provideLanguageModelChatInformation` (declares the picker model),
  `provideLanguageModelChatResponse` (streams the response via a
  `Progress<LanguageModelResponsePart>`), and `provideTokenCount`.
- Copilot is reached with `vscode.lm.selectChatModels({ vendor: 'copilot' })`
  (returns an array, may be empty) then `model.sendRequest(messages, options,
  token)`, iterating `response.stream` and re-reporting each part.

**Marketplace shippability:** confirmed publishable, with one design constraint
uncovered at runtime (below). The provider registration surface is stable. The
one place verbatim forwarding touched a proposed API (System messages) is
avoided by a stable-API transform, so the final extension carries **no
`enabledApiProposals`** and remains marketplace-publishable.

### Runtime finding: System-role messages require a proposed API

On the first real forwarded request, `sendRequest` failed with:

> Extension 'ferry.ferry-spike' CANNOT use API proposal: languageModelSystem.

Cause: when Copilot Chat invokes the provider, the inbound `messages` include a
**System-role message** (Copilot's own system prompt). Re-sending a System-role
message via `vscode.lm` `sendRequest` is gated behind the `languageModelSystem`
proposed API. The stable `LanguageModelChatMessage` exposes only `User` and
`Assistant`; System is proposed-only. So a literally-verbatim passthrough touches
proposed surface, and any extension listing `enabledApiProposals` cannot be
published to the Marketplace. (Enabling the proposal in dev mode was attempted
first and proved unreliable to activate in stable VS Code, reinforcing that the
production path should not depend on it.)

- **Resolution (chosen):** stay on stable API by demoting any non-Assistant
  inbound message to User role before `sendRequest` (`provider.ts`). This is
  mitigation (a) from the original plan, validated now rather than deferred. The
  extension needs no proposed API and stays publishable. The log line reports
  `system_demoted=N` so the transform is observable per request.
- **Behavioral caveat (for M2 / owner):** Copilot now receives its system prompt
  as a leading User turn rather than a System message. This is expected to be
  benign for a passthrough, but answer-quality and agent-behavior impact should
  be watched during M2 daily-driving. If it ever proves material, the
  alternative is a private-VSIX-only distribution using the proposed API, which
  is viable for a single-developer tool but is an explicit owner decision.

The superseded proposed variant `registerChatModelProvider` /
`LanguageModelChatProvider2` in `vscode.proposed.chatProvider.d.ts` is
deliberately **not** used.

**Build status:** `tsc --noEmit` clean and `esbuild` bundle succeeds against
`@types/vscode@^1.104`, which confirms every API identifier above resolves
against the real stable type definitions.

## Part 2: runtime pass criteria (PENDING)

Run the Extension Development Host (F5 on `extension/`) with GitHub Copilot Chat
installed and signed in, select **Ferry Spike (passthrough)** in the model
picker, then record each result below. Timing lines land in the "Ferry Spike"
output channel (command: "Ferry Spike: Show timing log").

- [x] **Streaming is token-by-token.** Confirmed visibly incremental; the log
  shows `text_parts` of 7, 14, and 26 across requests, i.e. many streamed chunks
  rather than one buffered blob.
- [x] **Agent-mode tool loop survives forwarding.** An agent request emitted
  `tool_call_parts=2`, and a subsequent continuation turn arrived with
  `msgs_in=8` (mid tool-loop), completing end to end. Tool-call request/response
  round trips survive the forwarding.
- [x] **No reentrancy loop / deadlock.** Every request completed once; no
  re-entrant invocation. The `vendor: 'copilot'` guard held (our vendor is
  `ferry-spike`).
- [x] **Overhead under 500ms added TTFT.** `pre_dispatch_overhead` measured
  4 to 7ms across requests, against a 500ms budget. This is the apples-to-apples
  added cost: it covers `selectChatModels` plus message rebuild, and after
  `sendRequest` the latency is identical to a direct call.

### Measured numbers (live, model `claude-sonnet-4.6`)

The forwarded `ttft_from_entry` values (2466 to 7154ms) are not comparable to
the baseline (1279 to 1411ms) because the prompts differ: the baseline is a
trivial one-liner while the forwarded requests were real chat and agent prompts
with 89 tools offered. The added cost of the provider indirection is captured
entirely by `pre_dispatch_overhead`, since Copilot's own generation latency
after `sendRequest` is unaffected by the forwarding.

| Metric | Provider-forwarded | Direct baseline | Added by Ferry |
|---|---|---|---|
| select | 4 to 7ms | 11 to 23ms | negligible |
| pre_dispatch_overhead | 4 to 7ms | n/a | 4 to 7ms |
| ttft_from_entry | 2466 to 7154ms (varied prompts) | 1279 to 1411ms (trivial prompt) | not directly comparable; see above |

Raw log:

```
request done  select=4ms pre_dispatch_overhead=4ms ttft_from_entry=7154ms total=7154ms  msgs_in=3 system_demoted=1 tools_offered=89 text_parts=7 tool_call_parts=0
request done  select=5ms pre_dispatch_overhead=5ms ttft_from_entry=2466ms total=2467ms  msgs_in=5 system_demoted=1 tools_offered=89 text_parts=14 tool_call_parts=2
request done  select=7ms pre_dispatch_overhead=7ms ttft_from_entry=2868ms total=2869ms  msgs_in=8 system_demoted=1 tools_offered=89 text_parts=26 tool_call_parts=0
BASELINE (direct)  model=claude-sonnet-4.6 select=11ms ttft_from_entry=1411ms total=1411ms chars=117
BASELINE (direct)  model=claude-sonnet-4.6 select=23ms ttft_from_entry=1279ms total=1279ms chars=117
```

### Consent flow behavior

On first forwarded request, VS Code showed a permission prompt to allow the
extension to access Copilot models. After approval, forwarding worked and the
prompt did not reappear (consent is per-extension, not per-call). The one-time
notification path in `provider.ts` was therefore not exercised in the normal
flow, which is the intended behavior: the built-in VS Code consent UI handles
the grant, and our notification is a fallback for the explicit `NoPermissions`
error case.

## Verdict

**PASS.** A `LanguageModelChatProvider` can call `selectChatModels` and
`sendRequest` against Copilot from inside its own
`provideLanguageModelChatResponse` handler, stream the result back token-by-token,
and carry agent-mode tool-call round trips, at ~7ms added overhead on stable,
marketplace-publishable API. The core Ferry architecture (extension as uniform
dispatcher, Copilot routes via `vscode.lm` forwarding) is viable. The fallback
architecture (own-API-key `OpenAICompatBackend`) is not needed.

One design constraint carried into M2: inbound System-role messages are demoted
to User to stay on stable API (see the runtime finding above); watch for any
answer-quality impact during M2 daily-driving.
