# RR — Every setting and customization of the Gemini Live API for gemini-4-live and gemini-live-1, and what Citadel should adopt

Question: a complete catalogue of every setting, tuning and customization Google's Gemini Live API offers for its native-audio models `models/gemini-4-live` and `models/gemini-live-1`, read from the whole of its documentation, with a ranked list of what Citadel should adopt.

## Answer

Most of what Citadel could change sits in turn-taking: speech sensitivity, padding and the silence before a turn ends, with silence at a server default of [about 800 ms and 500–800 ms recommended](https://aistudio.google.com/docs/live-api/capabilities). The rest sits in tools: async functions whose results can be held [SILENT, WHEN_IDLE or INTERRUPT](https://aistudio.google.com/docs/live-api/tools), [Google Search grounding](https://aistudio.google.com/docs/live-api/tools), and [speech biasing of up to 1,000 terms](https://aistudio.google.com/docs/live-api/capabilities) for his chat names. Affective dialog is [not supported on either model](https://aistudio.google.com/docs/live-api/capabilities), and proactive audio is always on: [setting `proactive_audio: false` returns an error](https://aistudio.google.com/docs/live-api/capabilities). On the free tier, gemini-4-live has [RPM and RPD "Not set" while gemini-live-1 has 5 RPM and 20 RPD](https://aistudio.google.com/docs/rate-limits), so Citadel's current default model is the right one.

Notation. Models: **4L** = gemini-4-live, **L1** = gemini-live-1. Field paths are google-genai `LiveConnectConfig` (local `types.py`, lines 22575–22720 in the venv copy). Pipecat 1.19 means `pipecat/services/google/gemini_live/llm.py` in Citadel's venv (local read, lines cited); Pipecat builds its `LiveConnectConfig` once, in `_connect` (l.1465–1564). Any claim with no link is marked as unverified or local.

## Catalogue

### A. Speech output (voice, language)

| Knob | What he hears or gets | Values · default | Models | LiveConnectConfig field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Prebuilt voice | The speaker's timbre | Extended library, ["Extended voice library (over 2,000 preset voices)"](https://aistudio.google.com/docs/live-api/capabilities); other Live models get "30 preset voices". Default voice DISPUTED: ["the default voice (Zephyr)"](https://aistudio.google.com/docs/live-api/capabilities) when only a locale is set, vs ["Fola is the default voice on both gemini-live-1 and gemini-live-duplex-1, including when speech_config is omitted"](https://raw.githubusercontent.com/google-gemini/gemini-skills/main/skills/gemini-live-api-dev/SKILL.md). Pipecat defaults to Charon (local l.714–737) | 4L, L1 | `speech_config.voice_config.prebuilt_voice_config.voice_name`, or `speech_config.voice_config.voice` (["pass a prebuilt name, replicated `voice_...` ID, or stateless `voicekey_...`"](https://aistudio.google.com/docs/live-api/capabilities)) | `Settings.voice` → `prebuilt_voice_config.voice_name` only; `voice_config.voice` not exposed |
| Replicated (cloned) voice | His own or a chosen voice | ["For Tier 3 projects, `gemini-live-1` and `gemini-4-live` also support custom replicated voices"](https://aistudio.google.com/docs/live-api/capabilities) | 4L, L1 (Tier 3) | `speech_config.voice_config.voice` = `voice_...`/`voicekey_...`; SDK also has `voice_config.replicated_voice_config` (local types.py) | not exposed |
| Designed voices | — | ["Designed voices are not supported."](https://aistudio.google.com/docs/models/gemini-4-live) | neither | — | — |
| Output language | Locale of speech | ["you can also set `language_code` to a BCP-47 locale"](https://aistudio.google.com/docs/live-api/capabilities). DISPUTED format: SDK docstring says "The language code (ISO 639-1) for the speech synthesis" (local types.py SpeechConfig). Languages: ["support 70+ languages"](https://aistudio.google.com/docs/live-api/capabilities), ["70+ languages with automatic language detection/switching"](https://raw.githubusercontent.com/google-gemini/gemini-skills/main/skills/gemini-live-api-dev/SKILL.md) | 4L, L1 | `speech_config.language_code` | `Settings.language`, default `"en-US"` (local l.714–737) |
| Style, emotion, pace | Tone | No Live field. A pace prompt "don't reliably change the synthesized speaking rate" (Google Cloud best practices, relayed by digger 06, unquoted here). Prompt only | — | none (knob named without field) | — |
| Text normalization | Number and date reading | SDK has `speech_config.text_normalization` AUTO/ENABLED/DISABLED, "not supported in Vertex AI" (local types.py). No Live doc read mentions it, so unverified for Live | unverified | `speech_config.text_normalization` | not exposed |

### B. Generation and sampling

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| temperature, top_p, top_k | Randomness | No Live page states acceptance. Generic: ["Gemini 3.5 Flash … and Gemini 4 models silently ignore in-range values (HTTP `200` with no warning)"](https://aistudio.google.com/docs/troubleshooting) (not Live-specific, digger-read). The Live reference's not-supported list is ["responseLogprobs, responseMimeType, logprobs, responseSchema, responseJsonSchema, stopSequence, skipResponseCache, routingConfig, audioTimestamp"](https://aistudio.google.com/api-reference/live), so sampling is not on it. DISPUTED guidance: google/skills says "Keep `temperature >= 0.7` (default `1.0`)" for 2.5 affective contexts ([SKILL](https://github.com/google/skills/blob/main/skills/cloud/gemini-live-api/SKILL.md), digger-read) | unsettled for both | `temperature`, `top_p`, `top_k` (top level or `generation_config`) | `Settings.temperature/top_p/top_k` → `generation_config` |
| max_output_tokens | Caps reply length | Model limit: ["Output token limit 65,536"](https://aistudio.google.com/docs/models/gemini-4-live) ([L1 same](https://aistudio.google.com/docs/models/gemini-live-1)); Live acceptance unsettled | both | `max_output_tokens` | `Settings.max_tokens`, **default 4096** (local l.714–737) |
| presence/frequency penalty | Repetition | Rejected on the sibling gemini-4-live-translate: "`frequencyPenalty` / `presencePenalty` → rejected (`1007: not supported in generation config`)" ([forum, user report](https://discuss.ai.google.dev/t/bug-gemini-4-live-translate-audio-replays-previous-turn-mumbles-on-repeated-sentence-prefixes-outputtranscription-is-right/212159)); unsettled on 4L/L1 | unsettled | only `generation_config.*` (absent from LiveConnectConfig's top level, per digger 10) | `Settings.frequency_penalty/presence_penalty` |
| seed | Repeatability | Unsettled | unsettled | `seed` | `Settings.seed` |
| Response modality | Audio vs text out | Native-audio models answer in AUDIO; TEXT on 3.8-live gives "The requested combination of response modalities (TEXT) is not supported" ([issue](https://github.com/googleapis/python-genai/issues/1780), user comment) | AUDIO | `response_modalities` | `Settings.modalities` |
| Safety settings, labels | — | SDK fields exist (local); no Live doc read covers them | unverified | `safety_settings`, `labels` | not exposed |

### C. Thinking

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| thinking_level | Reasoning before speaking; more latency | ["Omit or set `MINIMAL` for fast default responses; set `LOW`, `MEDIUM`, or `HIGH` for background reasoning."](https://aistudio.google.com/docs/live-api/capabilities); L1 default "minimal" ([SKILL](https://raw.githubusercontent.com/google-gemini/gemini-skills/main/skills/gemini-live-api-dev/SKILL.md)) | both | `thinking_config.thinking_level` | `Settings.thinking={"thinking_level": …}` (Citadel sets it from `CITADEL_THINKING`); Pipecat defaults LOW only on "thinking" model ids (local l.553–577) |
| thinking_budget, XHIGH | — | ["`thinkingBudget` and `XHIGH` are rejected"](https://aistudio.google.com/docs/live-api/capabilities) (L1), "not supported" (4L) | neither | `thinking_config.thinking_budget` | via `Settings.thinking` dict (don't) |
| include_thoughts | Thought summaries returned | ["models that emit thought summaries (such as `gemini-4-live` and `gemini-3.8-live-extended-thinking`)"](https://aistudio.google.com/docs/live-api/capabilities); L1 not stated | 4L | `thinking_config.include_thoughts` | probably through the `Settings.thinking` dict, but that key path was not checked |
| Cost | — | Output price row is "Output price (including thinking tokens)" ([pricing](https://aistudio.google.com/docs/pricing)) | both | — | — |
| Side effect on tools | — | In LOW/MEDIUM/HIGH ["only `NON_BLOCKING` function declarations are allowed"](https://aistudio.google.com/docs/live-api/tools) and scheduling is unsupported | both | — | Pipecat still sends `scheduling` for async tools (local l.2133–2191) |

### D. Affective dialog, proactivity

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Affective dialog | Tone-adaptive replies | ["Supported on Gemini 2.5 Flash Live only. Not supported on Gemini Live 1, Gemini…"](https://aistudio.google.com/docs/live-api/capabilities) | neither | `enable_affective_dialog` | `Settings.enable_affective_dialog` (leave False) |
| Proactive audio | Model may stay silent when not addressed | Always on; ["setting `proactive_audio: false` returns an error"](https://aistudio.google.com/docs/live-api/capabilities) | both (fixed on) | `proactivity.proactive_audio` ([`proactivity` setup field](https://aistudio.google.com/api-reference/live)) | `Settings.proactivity` |
| Proactive video | Model reacts to what it sees | ["is off by default"](https://aistudio.google.com/docs/live-api/capabilities) | both | `proactivity.proactive_video` | `Settings.proactivity` |

### E. Realtime input: VAD, barge-in, turns

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Automatic VAD on/off | Server vs client turn detection | Disabled → client sends activity_start/end | both | `realtime_input_config.automatic_activity_detection.disabled` | `Settings.vad=GeminiVADParams(disabled=…)`; Pipecat then sends activity signals (local l.1033/1061) |
| Start-of-speech sensitivity | How easily his speech is detected | HIGH/LOW. Default DISPUTED: ["The default is START_SENSITIVITY_HIGH."](https://aistudio.google.com/api-reference/live) vs SDK "The default is START_SENSITIVITY_LOW for Gemini platform and START_SENSITIVITY_HIGH for Gemini Live" (local types.py) | both on BidiGenerateContent | `…automatic_activity_detection.start_of_speech_sensitivity` | `GeminiVADParams.start_sensitivity` |
| End-of-speech sensitivity | How fast a pause ends his turn | ["The default is END_SENSITIVITY_HIGH."](https://aistudio.google.com/api-reference/live) (same SDK dispute) | both | `…end_of_speech_sensitivity` | `GeminiVADParams.end_sensitivity` |
| prefix_padding_ms | Audio kept before detected speech | No default on the Live docs read (Vertex/Firebase say 0, relayed) | both | `…prefix_padding_ms` | `GeminiVADParams.prefix_padding_ms` |
| silence_duration_ms | Silence before the model answers | ["The server's internal default is approximately 800ms"](https://aistudio.google.com/docs/live-api/capabilities); "Recommended (500ms–800ms)." | both | `…silence_duration_ms` | `GeminiVADParams.silence_duration_ms` |
| Custom VAD on WebRTC | — | ["Rejected on WebRTC."](https://aistudio.google.com/docs/live-api/capabilities) (L1, Live Interactions WebRTC). Citadel reaches Gemini over Pipecat's WebSocket, so this does not apply | L1 WebRTC only | — | — |
| Barge-in (activity_handling) | Whether his speech cuts the model off | ["If unspecified, the default behavior is `START_OF_ACTIVITY_INTERRUPTS`."](https://aistudio.google.com/api-reference/live); NO_INTERRUPTION: ["The model's response will not be interrupted."](https://aistudio.google.com/api-reference/live). Model-scoped only for L1 on Live Interactions ([live-interactions](https://aistudio.google.com/docs/live-api/live-interactions), digger-read); BidiGenerateContent acceptance on 4L/L1 unverified | unverified on Bidi | `realtime_input_config.activity_handling` | not exposed ("`GeminiLiveLLMService` has no setting for it", [pipecat#7065](https://github.com/pipecat-ai/pipecat/issues/7065); confirmed locally) |
| turn_coverage | What counts as the user's turn | ONLY_ACTIVITY / ALL_INPUT / AUDIO_ACTIVITY_AND_ALL_VIDEO (local enum). The per-model default was NOT ON PAGE on either model page | both (field) | `realtime_input_config.turn_coverage` | `Settings.turn_coverage` (l.1559–1564) |
| Telephony VAD | Better on noisy phone audio | ["upgraded telephony Voice Activity Detection (VAD)"](https://aistudio.google.com/docs/models/gemini-4-live) — model behaviour, no field | 4L | none | — |
| explicit_vad_signal | Server sends VAD events | Documented only on Google Cloud pages (Vertex); no AI Studio page | Vertex-documented only | `explicit_vad_signal` | not exposed |
| interim_transcript_timestamp_enabled | — | SDK field only (local); no doc found | unverified | `realtime_input_config.interim_transcript_timestamp_enabled` | not exposed |
| Echo cancellation (client) | No self-interruption | ["Use WebRTC with browser acoustic echo cancellation (`echoCancellation: true`)."](https://aistudio.google.com/docs/live-api/best-practices) | client-side | — | browser side |
| Discard buffer on interrupt | Model stops at once | ["You must immediately discard your client-side audio buffer"](https://aistudio.google.com/docs/live-api/best-practices) | client-side | — | Pipecat handles interruptions |

### F. Transcription

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Input / output transcription | Text of both sides | on/off | both | `input_audio_transcription`, `output_audio_transcription` | always on, as bare `AudioTranscriptionConfig()` (local l.1465–1488) |
| Speech biasing | Names spelled right in transcripts | ["You can provide up to 1,000 terms, but best results are typically achieved with up to 100 terms."](https://aistudio.google.com/docs/live-api/capabilities); "input audio transcription with speech biasing (`custom_vocabulary`) on `gemini-live-1` and `gemini-4-live`" ([live-transcribe](https://aistudio.google.com/docs/live-api/live-transcribe), digger-read) | both | `input_audio_transcription.custom_vocabulary` | **not exposed** (hardcoded empty config) |
| language_codes, mode (VERBATIM/SMART), diarization, word_timestamp | — | SDK fields (local); an ADK maintainer says language_codes "isn't honored server-side yet for native audio models" ([adk#5542](https://github.com/google/adk-python/issues/5542), digger-read) | unsettled | `input_audio_transcription.*` | not exposed |

### G. Context, sessions, connection

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Context window compression | Long sessions survive | ["If not set, the default is 80% of the model's context window limit."](https://aistudio.google.com/api-reference/live); sliding target ["The default value is trigger_tokens/2."](https://aistudio.google.com/api-reference/live). Example: ["a compression trigger (e.g., 25,000 tokens) and a sliding window (e.g., 8,000 tokens)"](https://aistudio.google.com/docs/live-api/best-practices). Context ["Input token limit 131,072"](https://aistudio.google.com/docs/models/gemini-4-live) | both | `context_window_compression.trigger_tokens`, `.sliding_window.target_tokens` | `Settings.context_window_compression(enabled, trigger_tokens)`; `target_tokens` not exposed (l.1494–1507) |
| Session length without compression | — | 15 min for audio-only; ["audio-video sessions are limited to 2 minutes"](https://aistudio.google.com/docs/live-api/session-management) | both | — | — |
| Connection lifetime / GoAway | Socket recycles | ["around 60 minutes on `gemini-live-1` and `gemini-4-live` (with `GoAway` arriving around 57 minutes)"](https://aistudio.google.com/docs/live-api/session-management) | both | server message `go_away.time_left` | not handled (grep zero); Pipecat's reconnect covers the drop |
| Inactivity timeout | Idle sessions close | ["sessions enforce a **120-second** client inactivity timeout"](https://aistudio.google.com/docs/live-api/session-management) (close 1008, no GoAway); keep-alive silence ["billed at standard audio input token rates"](https://aistudio.google.com/docs/live-api/session-management) | both | — | — |
| Session resumption | Reconnect keeps the conversation | Handles ["valid for 2 hours after the last session's termination on `gemini-4-live`"](https://aistudio.google.com/docs/live-api/session-management); transparent: ["On `gemini-live-1`, `session_resumption.transparent = true` is not supported and is rejected."](https://aistudio.google.com/docs/live-api/session-management) | both (transparent only 4L) | `session_resumption.handle`, `.transparent` | handle stored and reused (l.2589–2594); transparent not exposed |
| Mid-session update | Change instructions or tools without reconnecting | ["you can update `system_instruction` or replace active `tools` during an open session without reconnecting"](https://aistudio.google.com/docs/live-api/session-management); a custom function must exist at setup only "if you plan to add or swap custom tools mid-session" | both | client message (send_context_update) | not exposed: "Settings are stored but not applied to the active connection" → reconnect (l.915–935) |
| History seeding | Start with prior turns | ["gemini-live-1 does not support history seeding yet; use gemini-4-live for setup.history_config"](https://raw.githubusercontent.com/google-gemini/gemini-skills/main/skills/gemini-live-api-dev/SKILL.md); on L1, ["`setup.history_config` … not supported yet"](https://aistudio.google.com/docs/models/gemini-live-1) | 4L | `history_config.initial_history_in_client_content` | not exposed |

### H. Media and audio formats

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Audio formats | — | ["Input audio is natively 16kHz"](https://aistudio.google.com/docs/live-api/capabilities); ["Audio output always uses a sample rate of 24kHz"](https://aistudio.google.com/docs/live-api/capabilities) | both | fixed | Pipecat resamples |
| Audio token rate | Cost and TPM | ["Audio is tokenized at a fixed rate of 25 tokens per second"](https://aistudio.google.com/docs/media-resolution) | both | — | — |
| Video input | Model sees a screen or camera | ["(max 1 frame per second)"](https://aistudio.google.com/docs/live-api/capabilities); video tokens: ["`low` and `medium` settings are treated identically (70 tokens)"](https://aistudio.google.com/docs/media-resolution), 280 for high | both | `media_resolution` | `Settings.media_resolution` (Pipecat's own docstring says 64/256 tokens, which is NOT ON PAGE) |

### I. Tools

| Knob | Effect | Values · default | Models | Field | Pipecat 1.19 |
|---|---|---|---|---|---|
| Function calling | His 9 fleet tools | ["function calling runs asynchronously (`NON_BLOCKING`) by default"](https://aistudio.google.com/docs/live-api/tools); BLOCKING ["supported in default/`MINIMAL` thinking mode"](https://aistudio.google.com/docs/live-api/tools) | both | `tools[].function_declarations[].behavior` | async handler (`cancel_on_interruption=False`) → NON_BLOCKING; others BLOCKING (l.609–647) |
| Result scheduling | Whether a tool result interrupts, waits or stays silent | INTERRUPT / WHEN_IDLE / SILENT ([tools](https://aistudio.google.com/docs/live-api/tools)); SDK says "Defaults to WHEN_IDLE" (local); unsupported in LOW+ thinking | both, MINIMAL only | `FunctionResponse.scheduling` | `run_llm=True` → WHEN_IDLE, `run_llm=False` → SILENT; INTERRUPT never sent (l.2133–2191) |
| Cancellation | Model drops an interrupted call | ["`tool_call_cancellation` is only emitted on interruption"](https://aistudio.google.com/docs/live-api/tools), for BLOCKING in default/MINIMAL. DISPUTED in practice: a [forum report](https://discuss.ai.google.dev/t/live-api-with-behavior-blocking-an-interrupting-turn-drops-the-pending-function-call-and-tool-call-cancellation-never-arrives/196216) says it never arrives (model unnamed) | documented for L1 | server message | handled by Pipecat's cancel path |
| Google Search grounding | Answers about the web | The tools table marks Search "Supported" on both ([tools](https://aistudio.google.com/docs/live-api/tools)); ["You can combine multiple tools within the Live API"](https://aistudio.google.com/docs/live-api/tools); paid: ["5,000 free search requests per month … then $14 per 1,000 requests"](https://aistudio.google.com/docs/pricing) | both | `tools=[{google_search:{}}, …]` | not a Setting; whether Pipecat's tools path passes a built-in tool through is unverified |
| Maps, code execution, URL context | — | "Not supported" for every listed model ([tools](https://aistudio.google.com/docs/live-api/tools)) | neither | — | — |

### J. Auth, limits, pricing

| Item | Value | Models |
|---|---|---|
| Ephemeral tokens | ["you'll have 1 minute to start new Live API sessions"](https://aistudio.google.com/docs/live-api/ephemeral-tokens), "30 minutes to send messages"; lockable with `live_connect_constraints`; L1 WebRTC uses `/v1beta/interactions/{id}/auth_tokens` | both; Citadel's server-side Pipecat does not need them |
| Free-tier limits | L1 row ["Free \| 5 \| 65,000 \| 20"](https://aistudio.google.com/docs/rate-limits); 4L row ["Free \| Not set \| 65,000 \| Not set"](https://aistudio.google.com/docs/rate-limits); L1 ["concurrent-session caps of 5 on the Free tier and 100 / 250 / 1,000 across Paid Tiers 1 to 3"](https://aistudio.google.com/docs/rate-limits); ["Rate limits are applied per project, not per API key."](https://aistudio.google.com/docs/rate-limits) | what counts as a Live "request" is undefined ([digger 13 sources](https://discuss.ai.google.dev/t/official-concurrent-session-rps-limits-for-gemini-live-api-where-are-they-documented/174664)) |
| Pricing | Free tier "Free of charge"; paid "$0.75 (text)" in, "$4.50 (text)" out, "$3.00 or $0.005/min (audio)" in, "$12.00 or $0.018/min (audio)" out ([pricing](https://aistudio.google.com/docs/pricing)) | both |
| Status | ["**Preview:** The Live API is in preview."](https://aistudio.google.com/api-reference/live); the models are "Stable" ([4L](https://aistudio.google.com/docs/models/gemini-4-live), [L1](https://aistudio.google.com/docs/models/gemini-live-1)); ["Gemini Live 1 … is now the recommended production Live model."](https://aistudio.google.com/docs/models/gemini-4-live) | |

### K. Prompting guidance (Google)

- Order the system instruction as ["agent persona, conversational rules, and guardrails, in this order"](https://aistudio.google.com/docs/live-api/best-practices).
- ["Be sure to tell Gemini under what conditions a tool call should be invoked."](https://aistudio.google.com/docs/live-api/best-practices)
- To pin the response language: ["RESPOND IN {OUTPUT_LANGUAGE}. YOU MUST RESPOND UNMISTAKABLY IN {OUTPUT_LANGUAGE}."](https://aistudio.google.com/docs/live-api/best-practices)
- ["Provide examples of what the models should and shouldn't do in the prompts"](https://aistudio.google.com/docs/live-api/best-practices); ["For best results, separate each agent into a distinct SI."](https://aistudio.google.com/docs/live-api/best-practices)

Vertex-only (not chased): `explicit_vad_signal` and an inline-sample `replicated_voice_config` appear only on Google Cloud pages.

## Ranked recommendations for Citadel

1. **Tune turn-taking.** Set `Settings.vad = GeminiVADParams(silence_duration_ms=500–600, end_sensitivity=END_SENSITIVITY_HIGH, start_sensitivity=START_SENSITIVITY_LOW or HIGH explicitly, prefix_padding_ms≈200)`. These map to `realtime_input_config.automatic_activity_detection.*`.
   - What he hears: answers come about 200–300 ms sooner than the ~800 ms default. Setting start sensitivity explicitly removes the HIGH-vs-LOW default dispute.
   - Cost: no tokens or quota.
   - Risk: a short silence cuts him off mid-thought. Raise it if that happens.
   - Route: Pipecat Settings.
2. **Hold background tool results quietly.** Make `watch`, `note` and `order` async (`cancel_on_interruption=False`), and return them with `run_llm=False`. Pipecat then sends `scheduling=SILENT`. Reads like `chat_read` and `chat_status` keep `run_llm=True`, which becomes `WHEN_IDLE`.
   - What he hears: the voice never stops a sentence to announce a tool result.
   - Cost: none.
   - Risk: scheduling is unsupported at thinking LOW or higher, and Pipecat still sends it. [pipecat#6166](https://github.com/pipecat-ai/pipecat/issues/6166) reports a 1007 close on a 3.8 thinking model. So pair this with #3.
   - Route: Pipecat function registration. This is model-agnostic.
3. **Keep thinking at MINIMAL (omit `CITADEL_THINKING`) as the default.** Use LOW only for a "plan" mode.
   - What he hears: the fastest replies.
   - Cost: thinking is billed at the output rate and counts toward the 65,000 TPM.
   - Risk: at LOW or higher every function must be NON_BLOCKING, with no scheduling.
   - Route: `Settings.thinking`.
4. **Bias transcription toward his vocabulary.** Set `input_audio_transcription=AudioTranscriptionConfig(custom_vocabulary=[chat names, agent names, project terms ≤100])`.
   - What he gets: transcripts that spell "chat_read targets" and agent names correctly. Whether this also improves the model's own understanding is not stated.
   - Cost: none documented.
   - Risk: low.
   - Route: not exposed. It needs a subclass of `GeminiLiveLLMService` that overrides `_connect`'s config, since Pipecat hardcodes `AudioTranscriptionConfig()`.
5. **Lower the compression trigger toward Google's example (`trigger_tokens` about 25,000).** Today Citadel triggers at 104,857 (80% of 131,072).
   - What he gets: a smaller context per turn. That is likely, but unverified, to ease the 65,000 TPM free cap. No doc read says whether the whole context counts toward TPM each turn.
   - Risk: older conversation is forgotten sooner.
   - Route: `Settings.context_window_compression.trigger_tokens`. `target_tokens` is not exposed and falls back to trigger/2.
6. **Add Google Search grounding:** `tools=[{google_search:{}}, function_declarations…]`.
   - What he hears: he can ask about docs and releases.
   - Cost: free tier "Free of charge"; paid after 5,000 a month.
   - Risk: combining it with functions is shown only in a model-agnostic example, and a March 2026 report says Search broke on a 2.5 Vertex model ([forum](https://discuss.ai.google.dev/t/live-api-google-search-grounding-treated-as-function-call-europe-west8-gemini-live-2-5-flash-native-audio/128825)).
   - Route: unverified through Pipecat's ToolsSchema. Test it.
7. **Try the extended voice library.** Pass a library voice name through `Settings.voice`, which becomes `prebuilt_voice_config.voice_name`; the docs say to ["Pass a prebuilt voice name in `speech_config.voice_config.prebuilt_voice_config`"](https://aistudio.google.com/docs/live-api/capabilities).
   - Gain: a more distinctive voice.
   - Cost: none.
   - Risk: no page read lists the 2,000 names.
   - Route: Pipecat Settings.
8. **Stay on gemini-4-live for the free tier.** It has no RPM or RPD cap there, while gemini-live-1 allows 5 a minute and 20 a day. gemini-4-live also alone allows history seeding and transparent resumption. Citadel's adapter comment treats a "request" as a session. That is still undocumented, so keep the conservative counting.
9. **Make idle a feature.** After 120 s of silence the socket closes with no GoAway. Let it close, and resume on the next utterance; the handle lasts 2 hours on gemini-4-live. Don't stream keep-alive silence, which is billed as audio input.
   - Route: Citadel's reconnect.
10. **Change instructions or tools mid-session without reconnecting (later).** The API's mid-session update would save a reconnect, which matters for gemini-live-1's 5/min and 20/day.
    - Route: not exposed in Pipecat 1.19. It needs custom client code.

Don't adopt:
- Affective dialog: unsupported on both models.
- `proactive_audio=false`: returns an error.
- Sampling fields: acceptance is unsettled, and Pipecat already sends `max_output_tokens=4096`, which is harmless for 1–2 sentence replies.
- `activity_handling=NO_INTERRUPTION`: unverified on BidiGenerateContent, and not in Pipecat.
- Video or media resolution: a 2-minute session cap without compression.
- `include_thoughts`: gemini-4-live only; it adds output tokens for nothing he hears.

## Coverage

- Setup and generation (lens: API conformance): partial. Sampling acceptance is unsettled. Reports: sub-rr/01-setup-generation-voices.md, sub-rr/06-sampling-voice-library.md, sub-rr/10-sampling-evidence.md.
- Realtime input, VAD and transcription (lens: protocol conformance): partial. activity_handling on Bidi is unverified, and the default sensitivity is disputed. Reports: sub-rr/02-realtime-input-vad.md, sub-rr/07-activity-handling-vad.md, sub-rr/11-activity-handling-defaults.md.
- Tools (lens: agent tool-protocol design): partial. Cancellation on gemini-4-live, combining Search with functions, and parallel calls are unsettled. Reports: sub-rr/03-tools.md, sub-rr/08-tools-scheduling-pipecat.md, sub-rr/12-tools-cancellation-combining.md.
- Session management (lens: platform operations): settled. Report: sub-rr/04-session-management.md.
- Models, pricing and limits (lens: quota operations): partial. What Live counts as a "request", and the concurrency cap on gemini-4-live, are undefined. Reports: sub-rr/05-models-pricing-limits.md, sub-rr/09-limits-billing.md, sub-rr/13-live-request-definition.md.
- Local code: Citadel adapter, Pipecat 1.19, google-genai (lens: source reading): settled. Read by the lead; no report.

Digging ended: a round settled nothing and added no sub-area.

## Verification

12 pages and 87 statements were checked, one WebFetch per page. NOT ON PAGE, and removed or reworded:
- that only gemini-4-live returns thoughts (3.8 extended thinking does too; gemini-live-1 is unstated);
- that every mid-session update needs a custom function on gemini-live-1 (only tool swaps do);
- the turn_coverage default on both model pages;
- the media-resolution figures of 64 and 256 tokens (the page gives 70 and 280 for video);
- that ephemeral tokens keep the API key on the server, as worded;
- history seeding on the gemini-4-live model page (confirmed on the gemini-skills SKILL.md instead);
- the default thinking level "minimal" on the gemini-live-1 model page (confirmed on SKILL.md).

UNCHECKED: none. The pricing page was read to character 100,000 of 123,678.

## Open rabbit holes

- Sampling fields accepted, ignored or rejected on gemini-4-live and gemini-live-1: dug, unsettled. Needs a live test.
- `activity_handling=NO_INTERRUPTION` on BidiGenerateContent: dug, unsettled.
- Default start and end sensitivity, Gemini platform vs Gemini Live: dug, unsettled.
- `tool_call_cancellation` on gemini-4-live, and the forum report that it never arrives: dug, unsettled.
- Parallel function calls, and whether the model waits for all of them: dug, unsettled.
- Search combined with functions on these two models: dug, unsettled.
- What counts as a Live "request", whether a resumed session costs a request or a slot, and the concurrency cap for gemini-4-live: dug, unsettled.
- The names of the 2,000+ library voices, and the replicated-voice cap and TTL (a 200-voice, 7-day figure was relayed without a quote): dug, unsettled.
- Whether context tokens count toward TPM on every turn: undug.
- Whether Pipecat passes a `google_search` tool through its ToolsSchema: undug.
- `explicit_vad_signal` server events: undug (Vertex).
- Whether `custom_vocabulary` affects the model's understanding beyond transcripts: undug.

## NOT READ

- https://docs.pipecat.ai/server/services/llm/gemini-live: HTTP 404. The local 1.19 source was read instead.
- https://github.com/google-gemini/cookbook/blob/main/quickstarts/Get_started_LiveAPI_tools.ipynb: page chrome only.
- https://firebase.google.com/docs/ai-logic/live-api/sessions and https://firebase.google.com/docs/ai-logic/live-api/configuration: not fetched.
- https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/gemini/2-5-flash-live-api and https://docs.cloud.google.com/gemini/platform/models/gemini/3-5-transcribe: snippets only. Both are Vertex.
- https://discuss.ai.google.dev/t/gemini-3-5-live-translate-preview-systeminstruction-is-accepted-and-silently-ignored-plus-polarity-reversals-on-long-sentences/179912: snippet only.
- https://raw.githubusercontent.com/googleapis/python-genai/main/google/genai/types.py: read only in part by the diggers. The local venv copy was read instead.
- https://aistudio.google.com/docs/pricing: characters 100,000 to 123,678.
