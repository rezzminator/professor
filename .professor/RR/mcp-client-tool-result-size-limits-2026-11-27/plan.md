# RR — per-client MCP tool-result size limits and how servers stay under them

Question: how does each coding-agent client limit the size of one tool result, and how do MCP servers that return long page or document text stay under those limits?

1. Claude Code limit — settled when the official docs section "MCP output limits and warnings" (and changelog) state number, unit, default, warning threshold, env var, over-limit behaviour, since-version, and per-tool maxResultSizeChars.
Lens: client maintainers' docs/changelog reading — method: read official docs + release notes + source/issues; sources: code.claude.com docs, CHANGELOG, anthropics/claude-code issues.
2. Codex CLI limit — settled when openai/codex source or official docs state the truncation limit for MCP results, unit, default, config key (tool_output_token_limit / per-tool), over-limit behaviour, version.
Lens: source-code reading — method: read truncation code and config schema; sources: openai/codex repo (config docs, truncate.rs, mcp handler), release notes.
3. OpenCode limit — settled when sst/anomalyco opencode source/docs state any limit on MCP tool results (truncation constants, unit, config, behaviour) or searches show none.
Lens: source-code reading — method: read tool wrapper/truncate code; sources: sst/opencode repo (src/tool/truncation, mcp), docs.
4. MCP spec guidance — settled when spec text (latest revision) on pagination, resource_link, content blocks, structuredContent, and any size guidance are quoted.
Lens: protocol standards analysis — method: read spec sections; sources: modelcontextprotocol.io specification.
5. Server practice — settled when several widely used page/document-text MCP servers (fetch, firecrawl, context7, playwright, etc.) are shown with their bounding parameters (max_length/start_index, token budget, cursor) and truncation notices.
Lens: reference-implementation reading — method: read server tool schemas and code; sources: modelcontextprotocol/servers fetch, context7, firecrawl repos.

Opening reads: Claude Code mcp doc fetch cut off before the limits section (UNREAD for it); Codex issue #6544 shows ~10 KiB/256 lines since v0.56 (issue, not docs).
