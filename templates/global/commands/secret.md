---
# professor: SOURCE TEMPLATE — edit here for a framework change (routes through the `pcm` agent); project-scaffold customization belongs in its installed local source; engine mirrors are never hand-edited.
name: secret
description: 'USER-ONLY Passes a value unseen — `/secret <value>` on a Claude seat saves it to a private file the agent uses only by path; on Codex and OpenCode seats it reaches the model.'
argument-hint: "<value>"
disable-model-invocation: true
---

# Secret

On a Claude seat the `pfm internal command-intercept` UserPromptSubmit hook intercepts `/secret`, so the value never reaches the model. Reaching this body means the value was sent to the model provider:

- Claude seat: the hook did not run.
- Codex or OpenCode seat: no hook intercepts `/secret` there.

Reply in one plain line: the secret was sent to the model provider, so rotate it; on a Claude seat, check `pfm doctor`; on a Codex or OpenCode seat, use a Claude seat for `/secret`. NEVER repeat, quote, store or act on the value, in this reply or any later one.
