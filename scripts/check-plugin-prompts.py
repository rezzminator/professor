#!/usr/bin/env python3
"""check-plugin-prompts.py [ROOT] — every plugin's standing text sits in a stable, cacheable place.

Claude Code sends the tool list first in a request, so an always-on plugin text is
the description of one of its tools, and stays cached only while it is the same in
every chat. This runs the real `claude` twice, non-interactively, with every plugin
ROOT's marketplace lists loaded from its checkout (default ROOT: the current
directory), against a stand-in for the Anthropic API served here on a loopback port;
no request reaches a model. The runs differ in load order, HOME, config and working
directory. In the first request of the main loop and of a sub-agent it then compares
the plugin tools, and fails, naming plugin, tool and loop, when their order, a
description or an input schema differs, a description is cut or has 4096 characters
or more, or a description names another listed plugin.

Isolation: each run has its own temporary HOME, config and working directory and an
environment built from nothing, all removed on exit. Every proxy variable points at
the stand-in, so a request to any other host is recorded there, refused, and fails
the run; a program ignoring the proxy variables would not be seen. The plugin
binaries a first use downloads are supplied: harvester and crosschat, whose MCP
servers have tools, are built from their checkouts; callmeter and engine-sync, whose hooks have none, are
silent stubs, and so is the `claude` a rename shim calls.

Output: `{loop}  {tool}  {n} characters` per judged tool, what was not judged and
why, `FAIL {violation}` lines, then `plugin prompts: …` with the counts. Exit 0 all
pass, 1 a violation or a broken run, 2 could not look (no claude binary, a plugin not
checked out, an MCP server not built): `NOT CHECKED: …`, never a pass.
"""

from __future__ import annotations

import configparser
from dataclasses import dataclass, field
import http.server
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
from urllib.parse import urlsplit

MAIN, SUB = LOOPS = ("main loop", "sub-agent")
MAIN_PROMPT = "Stand-in check: start the sub-agent."
SUB_PROMPT = "Stand-in check: answer done."
LIMIT = 4096  # Claude Code cuts a description this long or longer and ends it CUT
CUT = "[truncated]"
# Names that are ordinary words, or the family's: these count only as `{name} plugin` or in a tool prefix.
WORD_NAMES = {"flights", "harvester", "professor"}
RUN_LIMIT = 300  # seconds; only a hung claude, go build or harvester daemon reaches it


class CouldNotLook(Exception):
    pass


# --- the judging: plain data in, lines out ---


@dataclass
class Plugin:
    name: str
    path: Path
    module: bool = False
    servers: tuple[str, ...] = ()


@dataclass
class Run:
    label: str
    loops: dict[str, list[dict]] = field(default_factory=dict)  # each loop's first request's tools
    deferred: dict[str, set[str]] = field(default_factory=dict)  # tools that request names without their text
    registered: list[str] = field(default_factory=list)
    loaded: set[str] = field(default_factory=set)
    modules: set[str] = field(default_factory=set)
    errors: dict[str, str] = field(default_factory=dict)
    servers: dict[str, str] = field(default_factory=dict)
    outside: list[str] = field(default_factory=list)
    error: str = ""
    version: str = ""


def prefixes(plugin: str) -> tuple[str, str]:
    """How a tool the plugin registers starts, and a tool of an MCP server it configures."""
    return f"mcp__{plugin}__", f"mcp__plugin_{plugin}_"


def owner(tool: str, plugins: list[Plugin]) -> str | None:
    return next((p.name for p in plugins if tool.startswith(prefixes(p.name))), None)


def plugin_tools(run: Run, loop: str, plugins: list[Plugin]) -> list[dict]:
    return [t for t in run.loops.get(loop, []) if owner(t["name"], plugins)]


def length(text: str) -> int:
    """Characters as Claude Code, a JavaScript program, counts them: UTF-16 units."""
    return len(text.encode("utf-16-le", "surrogatepass")) // 2


def names_plugin(text: str, plugin: str) -> str | None:
    name = re.escape(plugin)
    word = rf"(?<![\w-]){name}" + (r"[`'\"*]*\s+plugin\b" if plugin in WORD_NAMES else r"(?![\w-])")
    found = re.search("|".join([*map(re.escape, prefixes(plugin)), word]), text, re.IGNORECASE)
    return found.group(0) if found else None


def excerpts(first: str, second: str) -> str:
    at = next((i for i, (a, b) in enumerate(zip(first, second)) if a != b), min(len(first), len(second)))
    start = max(0, at - 40)
    return f"{first[start:at + 40]!r} / {second[start:at + 40]!r}"


def judge_run(plugins: list[Plugin], run: Run) -> list[str]:
    bad = [f"run {run.label}: {run.error}"] if run.error else []
    bad += [f"run {run.label}: a request went to {host}, not to the stand-in" for host in dict.fromkeys(run.outside)]
    for p in plugins:
        if p.name not in run.loaded:
            bad.append(f"{p.name}: Claude Code did not load the plugin in run {run.label}")
            continue
        if p.name in run.errors or (p.module and p.name not in run.modules):
            why = f": {run.errors[p.name]}" if p.name in run.errors else ""
            bad.append(f"{p.name}: its module did not load in run {run.label}{why}")
        for server in p.servers:
            status = run.servers.get(f"plugin:{p.name}:{server}", "not started")
            if status != "connected":
                bad.append(f"{p.name}: its MCP server {server} is {status} in run {run.label}")
    for loop in LOOPS:
        if loop not in run.loops:
            bad.append(f"run {run.label}: no {loop} request was recorded")
        elif not plugin_tools(run, loop, plugins):
            bad.append(f"run {run.label}: the {loop}'s request holds no plugin tool")
    return bad


def judge_text(where: str, tool: dict, plugins: list[Plugin], own: str) -> list[str]:
    text = tool.get("description") or ""
    bad = []
    if text.rstrip().endswith(CUT):
        bad.append(f"{where}: its description was cut, it ends {CUT}")
    elif length(text) >= LIMIT:
        bad.append(f"{where}: its description is {length(text)} characters, {LIMIT} or more: Claude Code cuts it")
    for p in plugins:
        named = names_plugin(text, p.name) if p.name != own else None
        if named:
            bad.append(f"{where}: its description names the plugin {p.name}: {named!r}")
    return bad


def judge_loop(plugins: list[Plugin], loop: str, first: Run, second: Run) -> list[str]:
    one, two = ({t["name"]: t for t in plugin_tools(r, loop, plugins)} for r in (first, second))

    def where(name: str) -> str:
        return f"{owner(name, plugins)}: {name} ({loop})"

    bad = [f"{where(n)}: offered in run {run.label} only"
           for run, mine, other in ((first, one, two), (second, two, one)) for n in mine if n not in other]
    shared = [n for n in one if n in two]
    for name, instead in zip(shared, [n for n in two if n in one]):
        if name != instead:
            bad.append(f"{where(name)}: the order of the plugin tools differs, {instead} is in its place in run {second.label}")
            break
    for name in shared:
        texts = [t.get("description") or "" for t in (one[name], two[name])]
        schemas = [json.dumps(t.get("input_schema"), sort_keys=True, ensure_ascii=False) for t in (one[name], two[name])]
        for what, (a, b) in (("description", texts), ("input schema", schemas)):
            if a != b:
                bad.append(f"{where(name)}: its {what} differs between the runs: {excerpts(a, b)}")
    for name, tool in {**two, **one}.items():
        bad += judge_text(where(name), tool, plugins, owner(name, plugins))
    return bad


def judge(plugins: list[Plugin], first: Run, second: Run) -> list[str]:
    """Every violation, one line each; empty is a pass."""
    bad = judge_run(plugins, first) + judge_run(plugins, second)
    for loop in LOOPS:
        if loop in first.loops and loop in second.loops and all(plugin_tools(r, loop, plugins) for r in (first, second)):
            bad += judge_loop(plugins, loop, first, second)
    return bad


def report(plugins: list[Plugin], run: Run) -> list[str]:
    """What was judged, and each registered tool or plugin that was not, with the reason."""
    judged = [(loop, t["name"], length(t.get("description") or ""))
              for loop in LOOPS for t in plugin_tools(run, loop, plugins)]
    lines = [f"{loop}  {name}  {count} characters" for loop, name, count in judged]
    registered = [n for n in run.registered if owner(n, plugins)]
    unsent = [n for n in registered if n not in {name for _, name, _ in judged}]
    deferred = [n for n in unsent if any(n in names for names in run.deferred.values())]
    lines += [f"not judged, sent by name only (deferred): {n}" for n in deferred]
    lines += [f"not judged, offered to neither loop: {n}" for n in unsent if n not in deferred]
    with_tools = {owner(n, plugins) for n in [*registered, *(name for _, name, _ in judged)]}
    return lines + [f"registers no tool: {p.name}" for p in plugins if p.name not in with_tools]


# --- the running ---


class StandIn(http.server.ThreadingHTTPServer):
    """Serves the Messages API to one run and records its requests; as its proxy, whatever it meant for others."""

    daemon_threads = True

    def __init__(self) -> None:
        super().__init__(("127.0.0.1", 0), Handler)
        self.port = self.server_address[1]
        self.requests: list[dict] = []
        self.outside: list[str] = []

    def __enter__(self) -> StandIn:
        threading.Thread(target=self.serve_forever, daemon=True).start()
        return self

    def __exit__(self, *_exc) -> None:
        self.shutdown()
        self.server_close()

    def handle_error(self, request, client_address) -> None:
        if not isinstance(sys.exc_info()[1], ConnectionError):  # a client that hung up early is no fault
            super().handle_error(request, client_address)


def said(message: dict) -> str:
    """A message's own text, without tool calls and results."""
    content = message.get("content")
    if isinstance(content, str):
        return content
    return "\n".join(block.get("text", "") for block in content or [] if block.get("type") == "text")


def loop_of(request: dict) -> str | None:
    text = "\n".join(said(m) for m in request.get("messages", []) if m.get("role") == "user")
    if not request.get("tools"):
        return None  # a side call, a title for instance, not a loop
    return SUB if SUB_PROMPT in text else MAIN if MAIN_PROMPT in text else None


class Handler(http.server.BaseHTTPRequestHandler):
    server: StandIn

    def log_message(self, *_args) -> None:
        pass  # the requests are the record

    def answer(self, status: int, body: bytes = b"", kind: str = "application/json") -> None:
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_CONNECT(self) -> None:
        self.server.outside.append(self.path)
        self.answer(502)

    def do_GET(self) -> None:
        host = urlsplit(self.path).netloc
        if host:
            self.server.outside.append(host)
        self.answer(502 if host else 404)

    do_HEAD = do_PUT = do_DELETE = do_GET

    def do_POST(self) -> None:
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        target = urlsplit(self.path)
        if target.netloc or target.path != "/v1/messages":
            return self.do_GET()
        try:
            request = json.loads(body)
        except ValueError as err:
            print(f"stand-in: unreadable request body: {err}", file=sys.stderr)
            return self.answer(400)
        first = loop_of(request) == MAIN and not any(loop_of(r) == MAIN for r in self.server.requests)
        self.server.requests.append(request)
        self.answer(200, reply(request.get("model", ""), spawn=first), "text/event-stream")


def reply(model: str, spawn: bool) -> bytes:
    """A whole streamed answer: the Agent call that starts a sub-agent, or the word done."""
    if spawn:
        call = {"description": "Stand-in check", "prompt": SUB_PROMPT, "subagent_type": "general-purpose",
                "run_in_background": False}
        block = {"type": "tool_use", "id": "toolu_standin", "name": "Agent", "input": {}}
        delta = {"type": "input_json_delta", "partial_json": json.dumps(call)}
    else:
        block, delta = {"type": "text", "text": ""}, {"type": "text_delta", "text": "done"}
    events = [
        {"type": "message_start", "message": {
            "id": "msg_standin", "type": "message", "role": "assistant", "model": model, "content": [],
            "stop_reason": None, "stop_sequence": None, "usage": {"input_tokens": 1, "output_tokens": 1}}},
        {"type": "content_block_start", "index": 0, "content_block": block},
        {"type": "content_block_delta", "index": 0, "delta": delta},
        {"type": "content_block_stop", "index": 0},
        {"type": "message_delta", "delta": {"stop_reason": "tool_use" if spawn else "end_turn", "stop_sequence": None},
         "usage": {"output_tokens": 1}},
        {"type": "message_stop"},
    ]
    return "".join(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in events).encode()


def read_json(path: Path) -> dict:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as err:
        raise CouldNotLook(f"{path}: {err}") from err
    if not isinstance(data, dict):
        raise CouldNotLook(f"{path}: not a JSON object")
    return data


def listed_plugins(root: Path) -> list[Plugin]:
    entries = read_json(root / ".claude-plugin/marketplace.json").get("plugins")
    if not entries:
        raise CouldNotLook("the marketplace lists no plugin")
    modules = configparser.ConfigParser(interpolation=None)
    modules.read(root / ".gitmodules", encoding="utf-8")
    checkouts = {modules[s]["url"]: modules[s]["path"] for s in modules.sections()}
    plugins = []
    for entry in entries:
        name, source = entry["name"], entry["source"]
        if isinstance(source, dict):
            if source.get("url") not in checkouts:
                raise CouldNotLook(f"{name}: .gitmodules has no checkout of {source.get('url')}")
            source = os.path.join(checkouts[source["url"]], source.get("path", "."))
        path = root / os.path.normpath(source)
        if not (path / ".claude-plugin/plugin.json").is_file():
            raise CouldNotLook(f"{name}: no .claude-plugin/plugin.json under {path.relative_to(root)}; "
                               "is its submodule checked out?")
        hooks, mcp = path / "hooks/hooks.json", path / ".mcp.json"
        servers = read_json(path / ".claude-plugin/plugin.json").get("mcpServers") or {}
        if mcp.is_file():
            servers = {**servers, **read_json(mcp).get("mcpServers", {})}
        plugins.append(Plugin(name, path, module=hooks.is_file() and bool(read_json(hooks).get("modules")),
                              servers=tuple(servers)))
    return plugins


def find_claude() -> Path:
    """The binary itself: a launcher script or a version manager's shim would leave this run's HOME."""
    for folder in os.get_exec_path():
        path = Path(folder, "claude")
        if path.is_file() and os.access(path, os.X_OK) and path.resolve().name != "mise":
            with path.open("rb") as file:
                if file.read(2) != b"#!":
                    return path.resolve()
    builds = [p for p in Path.home().glob(".local/share/claude/versions/*") if re.fullmatch(r"\d+\.\d+\.\d+", p.name)]
    if not builds:
        raise CouldNotLook("no claude binary on PATH (a launcher script does not count) "
                           "nor under ~/.local/share/claude/versions")
    return max(builds, key=lambda p: [int(n) for n in p.name.split(".")])


def executable(path: Path, text: str) -> None:
    path.write_text(f"#!/bin/sh\n{text}\n", encoding="utf-8")
    path.chmod(0o755)


def build_server(plugins: list[Plugin], name: str, scratch: Path) -> tuple[Path, str] | None:
    plugin = next((p for p in plugins if p.name == name), None)
    if plugin is None:
        return None
    binary = scratch / name
    try:
        built = subprocess.run(["go", "build", "-buildvcs=false", "-o", str(binary), f"./cmd/{name}"],
                               cwd=plugin.path.parent.parent, env={**os.environ, "CGO_ENABLED": "0"},
                               capture_output=True, text=True, timeout=RUN_LIMIT)
    except (OSError, subprocess.TimeoutExpired) as err:
        raise CouldNotLook(f"{name}: its MCP server could not be built: {err}") from err
    if built.returncode:
        raise CouldNotLook(f"{name}: its MCP server could not be built: {built.stderr.strip()[-1500:]}")
    return binary, read_json(plugin.path / ".claude-plugin/plugin.json")["version"]


def read_debug(log: str) -> tuple[set[str], dict[str, str]]:
    """The --plugin-dir plugins whose module loaded, and why a module or its session start failed."""
    loaded = set(re.findall(r"hooks module (\S+)@inline loaded \(", log))
    errors = re.findall(r"\[ERROR\] (\S+): (?:hooks module did not load|session\.start hook skipped): (.*)", log)
    return loaded, dict(errors)


def start(claude: Path, plugins: list[Plugin], label: str, home: Path, stubs: Path,
          harvester: tuple[Path, str] | None, crosschat: tuple[Path, str] | None) -> Run:
    """One whole chat of the real claude against its own stand-in, read into a Run."""
    config, work, temp = home / "config", home / f"work-{label}", home / "tmp"
    for folder in (home, config, work, temp):
        folder.mkdir(mode=0o700)
    run = Run(label)
    debug = home / "debug.log"
    with StandIn() as stand_in:
        url = f"http://127.0.0.1:{stand_in.port}"
        proxies = {name: url for proxy in ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY") for name in (proxy, proxy.lower())}
        env = {
            "PATH": os.pathsep.join([str(stubs), str(Path(sys.executable).parent), "/usr/local/bin", "/usr/bin", "/bin"]),
            "HOME": str(home), "CLAUDE_CONFIG_DIR": str(config), "TMPDIR": str(temp), "CLAUDE_CODE_TMPDIR": str(temp),
            "LANG": "C.UTF-8", **proxies, "NO_PROXY": "127.0.0.1", "no_proxy": "127.0.0.1",
            "ANTHROPIC_BASE_URL": url, "ANTHROPIC_API_KEY": "dummy",
            "CLAUDE_CODE_ENABLE_FUNCTION_HOOKS": "1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "DISABLE_AUTOUPDATER": "1", "DO_NOT_TRACK": "1",
            "CALLMETER_BIN": str(stubs / "hook"), "ENGINE_SYNC_BIN": str(stubs / "hook"),
        }
        if crosschat:
            env["CROSSCHAT_BIN"] = str(crosschat[0])
        server = None
        if harvester:
            source, version = harvester
            server = home / f".local/share/harvester/bin/{version}/harvester"  # where its wrapper looks first
            server.parent.mkdir(parents=True)
            shutil.copyfile(source, server)
            server.chmod(0o700)  # its daemon refuses a binary others can write
        command = [str(claude), "-p", MAIN_PROMPT, "--output-format", "stream-json", "--verbose", "--debug-file", str(debug)]
        for plugin in plugins:
            command += ["--plugin-dir", str(plugin.path)]
        # Files, not pipes: a hook left running holds a pipe open long after claude ended.
        outputs = [home / f"{label}.out", home / f"{label}.err"]
        with outputs[0].open("wb") as out_file, outputs[1].open("wb") as err_file:
            process = subprocess.Popen(command, cwd=work, env=env, stdin=subprocess.DEVNULL, stdout=out_file,
                                       stderr=err_file, start_new_session=True)
        try:
            process.wait(timeout=RUN_LIMIT)
            out, err = (path.read_text(encoding="utf-8", errors="replace") for path in outputs)
            if process.returncode:
                run.error = f"claude exited {process.returncode}: {(err.strip() or out.strip())[-1500:]}"
        except subprocess.TimeoutExpired:
            out, run.error = "", f"claude did not end within {RUN_LIMIT} s"
        finally:
            try:
                os.killpg(process.pid, signal.SIGKILL)  # the hooks it left running, or claude itself
            except ProcessLookupError:
                pass  # none left
            process.wait()
            if server:  # its daemon leaves the process group
                try:
                    stopped = subprocess.run([str(server), "stop"], cwd=work, env=env, capture_output=True, text=True,
                                             timeout=RUN_LIMIT)
                    if stopped.returncode and "daemon is absent" not in stopped.stderr:
                        run.error = run.error or f"harvester's daemon did not stop: {stopped.stderr.strip()}"
                except subprocess.TimeoutExpired:
                    run.error = run.error or f"harvester's daemon did not stop within {RUN_LIMIT} s"
        run.outside = list(stand_in.outside)
        for request in stand_in.requests:
            loop = loop_of(request)
            if loop and loop not in run.loops:
                run.loops[loop] = request["tools"]
                lines = {line for m in request["messages"] for line in said(m).splitlines()}
                run.deferred[loop] = {line for line in lines if line.startswith("mcp__")}
    for line in out.splitlines():
        event = json.loads(line) if line.startswith("{") else {}
        if event.get("subtype") == "init":
            run.version = event.get("claude_code_version", "")
            run.registered = [t for t in event.get("tools", []) if t.startswith("mcp__")]
            run.loaded = {p["name"] for p in event.get("plugins", [])}
            run.servers = {s["name"]: s["status"] for s in event.get("mcp_servers", [])}
            break
    if debug.is_file():
        run.modules, run.errors = read_debug(debug.read_text(encoding="utf-8", errors="replace"))
    return run


def main(argv: list[str]) -> int:
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))  # so the scratch directory goes too
    root = Path(argv[1] if len(argv) > 1 else ".").resolve()
    try:
        plugins = listed_plugins(root)
        claude = find_claude()
        with tempfile.TemporaryDirectory(prefix="plugin-prompts-") as tmp:
            scratch = Path(tmp).resolve()
            stubs = scratch / "bin"
            stubs.mkdir()
            executable(stubs / "hook", "cat >/dev/null")
            executable(stubs / "claude", "echo 'not available inside check-plugin-prompts.py' >&2; exit 1")
            harvester = build_server(plugins, "harvester", scratch)
            crosschat = build_server(plugins, "crosschat", scratch)
            first = start(claude, plugins, "listed-order", scratch / "a", stubs, harvester, crosschat)
            second = start(claude, plugins[::-1], "reversed-order", scratch / "second", stubs, harvester, crosschat)
    except CouldNotLook as err:
        print(f"NOT CHECKED: {err}")
        return 2
    except (OSError, KeyError, ValueError) as err:  # a manifest or an event not shaped as read
        print(f"NOT CHECKED: {type(err).__name__}: {err}")
        return 2
    lines, failures = report(plugins, first), judge(plugins, first, second)
    for line in [*lines, *(f"FAIL {f}" for f in failures)]:
        print(line)
    counts = ", ".join(f"{len(plugin_tools(first, loop, plugins))} tools in the {loop}" for loop in LOOPS)
    print(f"plugin prompts: {len(plugins)} plugins, {counts}, 2 runs of claude {first.version or 'unknown'}, "
          f"{len(failures)} failed")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
