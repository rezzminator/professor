# RR — Every Gemini Live API setting for gemini-4-live and gemini-live-1, its LiveConnectConfig field and Pipecat 1.19 exposure, ranked for Citadel

Question: a complete catalogue of every setting, tuning and customization Google's Gemini Live API offers for its native-audio models models/gemini-4-live and models/gemini-live-1, read from the whole of its documentation, with a ranked list of what Citadel should adopt (one table per area: knob, effect, values/default, model support, google-genai LiveConnectConfig field, Pipecat 1.19 exposure).

Verbs: enumerate config knobs; map each to an SDK field and a framework parameter; decide which to adopt for a voice command center.

1. Setup config: generation, thinking, speech/voice library/custom voices, language — settled when the BidiGenerateContentSetup / GenerationConfig / SpeechConfig / ThinkingConfig reference and the speech-generation voice pages are quoted with field names, values and per-model support.
   Lens: API specification reading — method: field-by-field reading of the reference schema against the guide; sources: ai.google.dev / aistudio API reference for Live, speech-generation and voice-replication pages.
2. Realtime input, VAD, transcription, proactivity, affective dialog, media resolution, audio formats — settled when RealtimeInputConfig / AutomaticActivityDetection enums, defaults and per-model support are quoted from the reference and capabilities pages.
   Lens: speech-interface engineering — method: turn-taking parameter audit (endpointing, barge-in, padding) from protocol schema; sources: API reference #RealtimeInputConfig, capabilities, live-transcribe pages.
3. Tools — settled when the tools page is quoted for function calling, NON_BLOCKING + scheduling values, Google Search, URL context, code execution and any other built-in tool, with per-model support.
   Lens: agent tool-protocol design — method: reading the tool-call wire contract (FunctionDeclaration behavior, FunctionResponse scheduling); sources: Live tools page and API reference.
4. Session management and auth — settled when session-management and ephemeral-token pages are quoted for compression/sliding window, resumption, time limits, GoAway, context updates, token fields.
   Lens: distributed-systems reliability — method: connection lifecycle analysis from the documented protocol messages; sources: session-management, ephemeral-tokens pages, API reference.
5. Models, pricing, rate limits, languages, best practices — settled when the model pages for gemini-4-live and gemini-live-1, the pricing and rate-limit tables and the Live best-practices page are quoted.
   Lens: cloud cost/quota analysis — method: reading published price and quota tables per tier; sources: models pages, pricing page, rate-limits page, best-practices page.
6. Local code: google-genai types, Pipecat 1.19 gemini_live service, Citadel adapter — settled when each class's fields and Pipecat's Settings / LiveConnectConfig build are read from the installed files.
   Lens: source-code reading — method: reading class definitions in the installed packages; sources: local site-packages files (lead reads them).
