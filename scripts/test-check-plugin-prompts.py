#!/usr/bin/env python3
"""check-plugin-prompts.py's judging on built runs: a clean pair passes, each planted violation is named."""

from __future__ import annotations

import copy
import http.client
import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("check-plugin-prompts.py")
spec = importlib.util.spec_from_file_location("check_plugin_prompts", SCRIPT)
check = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = check
sys.dont_write_bytecode = True
spec.loader.exec_module(check)

PLUGINS = [
    check.Plugin("alpha-one", Path("alpha-one"), module=True),
    check.Plugin("beta-two", Path("beta-two"), module=True),
    check.Plugin("coined", Path("coined"), servers=("docs",)),
    check.Plugin("flights", Path("flights")),
    check.Plugin("professor", Path("professor")),
]
A, B, DOCS = "mcp__alpha-one__ask", "mcp__beta-two__tell", "mcp__plugin_coined_docs__read"


def tool(name: str, description: str) -> dict:
    return {"name": name, "description": description, "input_schema": {"type": "object", "properties": {}}}


def run(label: str) -> check.Run:
    tools = [tool("Bash", "Runs a command."), tool(A, "Asks."), tool(B, "Tells the user.")]
    return check.Run(
        label=label,
        loops={"main loop": copy.deepcopy(tools), "sub-agent": copy.deepcopy(tools[:2])},
        deferred={"main loop": {DOCS}, "sub-agent": {DOCS}},
        registered=[A, B, DOCS, "mcp__flights__scout"],
        loaded={"alpha-one", "beta-two", "coined", "flights", "professor"},
        modules={"alpha-one", "beta-two"},
        servers={"plugin:coined:docs": "connected"},
    )


def describe(text: str, loop: str = "main loop", at: int = 1):
    def plant(first, second):
        for each in (first, second):
            each.loops[loop][at]["description"] = text
    return plant


def changed(field: str, value, loop: str = "main loop"):
    def plant(_first, second):
        second.loops[loop][1][field] = value
    return plant


def swap(_first, second):
    tools = second.loops["main loop"]
    tools[1], tools[2] = tools[2], tools[1]


def drop(_first, second):
    del second.loops["main loop"][2]


def attribute(name: str, value):
    def plant(first, _second):
        setattr(first, name, value)
    return plant


def without(loop: str):
    def plant(first, _second):
        del first.loops[loop]
    return plant


def no_plugin_tools(first, second):
    for each in (first, second):
        each.loops["sub-agent"] = each.loops["sub-agent"][:1]


NAMES = "its description names the plugin "
LONG = "characters, 4096 or more: Claude Code cuts it"

# (case, the planting, the exact failures)
CASES = [
    ("clean", lambda first, second: None, []),
    ("order differs", swap,
     [f"alpha-one: {A} (main loop): the order of the plugin tools differs, {B} is in its place in run second"]),
    ("tool in one run only", drop, [f"beta-two: {B} (main loop): offered in run first only"]),
    ("description differs", changed("description", "Asks in /var/x."),
     [f"alpha-one: {A} (main loop): its description differs between the runs: 'Asks.' / 'Asks in /var/x.'"]),
    ("description differs for the sub-agent", changed("description", "Asked.", "sub-agent"),
     [f"alpha-one: {A} (sub-agent): its description differs between the runs: 'Asks.' / 'Asked.'"]),
    ("input schema differs", changed("input_schema", {"type": "object"}),
     [f"alpha-one: {A} (main loop): its input schema differs between the runs: "
      "'{\"properties\": {}, \"type\": \"object\"}' / '{\"type\": \"object\"}'"]),
    ("4095 characters", describe("x" * 4095), []),
    ("4096 characters", describe("x" * 4096), [f"alpha-one: {A} (main loop): its description is 4096 {LONG}"]),
    ("4097 characters", describe("x" * 4097), [f"alpha-one: {A} (main loop): its description is 4097 {LONG}"]),
    ("characters counted as Claude Code counts them", describe("\U0001F6EB" * 2048),
     [f"alpha-one: {A} (main loop): its description is 4096 {LONG}"]),
    ("cut", describe("Asks… [truncated]"),
     [f"alpha-one: {A} (main loop): its description was cut, it ends [truncated]"]),
    ("empty description", describe(""), []),
    ("hyphenated name", describe("As Beta-Two does."), [f"alpha-one: {A} (main loop): {NAMES}beta-two: 'Beta-Two'"]),
    ("coined name", describe("Read by coined."), [f"alpha-one: {A} (main loop): {NAMES}coined: 'coined'"]),
    ("tool prefix", describe("Then mcp__flights__scout."),
     [f"alpha-one: {A} (main loop): {NAMES}flights: 'mcp__flights__'"]),
    ("MCP server prefix", describe("Then mcp__plugin_coined_docs__read."),
     [f"alpha-one: {A} (main loop): {NAMES}coined: 'mcp__plugin_coined_'"]),
    ("word name as a plugin", describe("Needs the flights plugin."),
     [f"alpha-one: {A} (main loop): {NAMES}flights: 'flights plugin'"]),
    ("family name as a plugin", describe("Needs the `professor` plugin."),
     [f"alpha-one: {A} (main loop): {NAMES}professor: 'professor` plugin'"]),
    ("word and family names alone", describe("Books flights for a professor."), []),
    ("its own name", describe("alpha-one asks through mcp__alpha-one__ask."), []),
    ("a longer word", describe("alpha-one-more, beta-twofold, uncoined"), []),
    ("module not loaded", attribute("modules", {"beta-two"}), ["alpha-one: its module did not load in run first"]),
    ("module threw", attribute("errors", {"alpha-one": "boom"}), ["alpha-one: its module did not load in run first: boom"]),
    ("plugin not loaded", attribute("loaded", {"alpha-one", "beta-two", "coined", "flights"}),
     ["professor: Claude Code did not load the plugin in run first"]),
    ("MCP server failed", attribute("servers", {"plugin:coined:docs": "failed"}),
     ["coined: its MCP server docs is failed in run first"]),
    ("MCP server absent", attribute("servers", {}), ["coined: its MCP server docs is not started in run first"]),
    ("no plugin tool", no_plugin_tools,
     ["run first: the sub-agent's request holds no plugin tool",
      "run second: the sub-agent's request holds no plugin tool"]),
    ("no sub-agent request", without("sub-agent"), ["run first: no sub-agent request was recorded"]),
    ("no main loop request", without("main loop"), ["run first: no main loop request was recorded"]),
    ("a request elsewhere", attribute("outside", ["api.example.com:443"]),
     ["run first: a request went to api.example.com:443, not to the stand-in"]),
    ("claude failed", attribute("error", "claude exited 1: bad flag"), ["run first: claude exited 1: bad flag"]),
]


class PluginPrompts(unittest.TestCase):
    def test_each_planted_violation_is_named(self) -> None:
        for case, plant, want in CASES:
            with self.subTest(case):
                first, second = run("first"), run("second")
                plant(first, second)
                self.assertEqual(check.judge(PLUGINS, first, second), want)

    def test_report_names_what_was_judged_and_what_was_not(self) -> None:
        self.assertEqual(check.report(PLUGINS, run("first")), [
            f"main loop  {A}  5 characters",
            f"main loop  {B}  15 characters",
            f"sub-agent  {A}  5 characters",
            f"not judged, sent by name only (deferred): {DOCS}",
            "not judged, offered to neither loop: mcp__flights__scout",
            "registers no tool: professor",
        ])

    def test_debug_log_tells_a_loaded_module_from_a_broken_one(self) -> None:
        log = (
            "T [DEBUG] hooks module alpha-one@inline loaded (worker, environment 1, tier user); events: session.start\n"
            "T [DEBUG] hooks module late@inline loaded (worker, environment 2, tier user); events: session.start\n"
            "T [ERROR] late: session.start hook skipped: threw Error: boom\n"
            "T [ERROR] beta-two: hooks module did not load: p.ts does not parse\n"
            "T [DEBUG] hooks module cc-plugin-verbs@builtin loaded (native, environment 3, tier builtin); events: ui.verbs\n")
        self.assertEqual(check.read_debug(log), (
            {"alpha-one", "late"}, {"late": "threw Error: boom", "beta-two": "p.ts does not parse"}))

    def test_stand_in_records_what_was_meant_for_another_host(self) -> None:
        with check.StandIn() as stand_in:
            for method, target in (("CONNECT", "api.example.com:443"), ("GET", "http://example.com/x"),
                                   ("GET", "/v1/unknown")):
                connection = http.client.HTTPConnection("127.0.0.1", stand_in.port, timeout=30)
                connection.request(method, target)
                connection.getresponse().read()
                connection.close()
            self.assertEqual(stand_in.outside, ["api.example.com:443", "example.com"])

    def test_no_claude_binary_is_not_a_pass(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            launcher = Path(tmp) / "claude"
            launcher.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            launcher.chmod(0o755)
            result = subprocess.run(
                [sys.executable, str(SCRIPT), str(SCRIPT.parent.parent)], capture_output=True, text=True,
                env={"PATH": tmp, "HOME": tmp})
        self.assertEqual((result.returncode, result.stdout), (
            2, "NOT CHECKED: no claude binary on PATH (a launcher script does not count) "
               "nor under ~/.local/share/claude/versions\n"), result.stderr)

    def test_a_plugin_not_checked_out_or_a_manifest_not_shaped_as_read_is_not_a_pass(self) -> None:
        for entry, told in (
            ('{"name": "demo", "source": "./plugins/demo"}',
             "demo: no .claude-plugin/plugin.json under plugins/demo; is its submodule checked out?"),
            ('{"source": "./plugins/demo"}', "KeyError: 'name'"),
        ):
            with self.subTest(entry), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp).resolve()
                (root / ".claude-plugin").mkdir()
                (root / ".claude-plugin/marketplace.json").write_text(f'{{"plugins": [{entry}]}}', encoding="utf-8")
                result = subprocess.run([sys.executable, str(SCRIPT), str(root)], capture_output=True, text=True)
                self.assertEqual((result.returncode, result.stdout), (2, f"NOT CHECKED: {told}\n"), result.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
