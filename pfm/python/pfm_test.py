"""Behaviour of pfm.py over a scripted `pfm` first on PATH: what a script sees for each answer pfm can print."""

import contextlib
import importlib.util
import io
import json
import os
import pathlib
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
# By path: unittest imports this file as pfm.python.pfm_test, so the name `pfm` is the Go module's folder here.
_spec = importlib.util.spec_from_file_location("pfm_library", HERE / "pfm.py")
pfm = importlib.util.module_from_spec(_spec)
sys.modules["pfm_library"] = pfm
_spec.loader.exec_module(pfm)

FAKE = """#!{python}
import json, os, signal, socket, sys
root = {root!r}
verb, args = sys.argv[2], sys.argv[3:]
split = args.index("--") if "--" in args else len(args)
flags, words = args[:split], args[split + 1:]
body, path = None, ""
for flag in ("--file", "--prompt-file"):
    if flag in flags:
        path = flags[flags.index(flag) + 1]
        body = open(path, "rb").read().decode()
target = flags[flags.index("--name") + 1] if verb == "new" else words[0] if words else ""
with open(os.path.join(root, "calls", str(os.getpid())), "w") as log:
    json.dump({{"argv": sys.argv[1:], "body": body, "stdin": sys.stdin.read()}}, log)
answers = json.load(open(os.path.join(root, "answers.json")))
key = (verb + " " + target).strip()
answer = answers.get(key, {{"exit": 97, "err": "unscripted: " + key}})
if "then" in answer:  # what the next run of the same call prints
    answers[key] = answer["then"]
    json.dump(answers, open(os.path.join(root, "answers.json"), "w"))
if "door" in answer:
    door = socket.create_connection(("127.0.0.1", answer["door"]))
    door.recv(1)
if answer.get("hang"):
    signal.pause()
sys.stdout.write(answer.get("out", ""))
sys.stderr.write(answer.get("err", "").replace("BODY", path))
sys.stdout.flush()
if answer.get("signal"):
    os.kill(os.getpid(), answer["signal"])
sys.exit(answer.get("exit", 0))
"""

IDLE = {"out": '{"name": "a", "state": "idle", "idle_seconds": 4, "engine": "cc", "socket": "x"}\n'}
DEAD = {"out": '{"name": "a", "state": "dead", "idle_seconds": 0, "engine": "cc"}\n', "exit": 3}
MISSING = {"out": "a\tnot-found\n", "err": 'pfm chat: no chat named "a"\n', "exit": 4}
AMBIGUOUS = {"err": 'pfm chat: "a" matches 2 chats in the roster; address by thread id:\n'
                    '  thread id 1 (socket s, pane p, name "a")\n  thread id 2 (socket s, pane q, name "a")\n',
             "exit": 2}


def state(word, **more):
    return {"out": json.dumps({"name": "a", "state": word, "idle_seconds": 0, "engine": "cc", **more})}


def row(name, address=None, machine="devbox", session=None, **more):
    found = {"machine": machine, "name": name, "session": session or name, "state": "idle", "presence": "native",
             **more}
    return {**found, "address": address} if address else found


def listing(*rows, failures=(), **more):
    return {"out": json.dumps({"chats": rows, "failures": failures}), **more}


class PfmCase(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory(prefix="pfm-python-")
        self.addCleanup(folder.cleanup)
        self.root = folder.name
        os.mkdir(os.path.join(self.root, "calls"))
        self.binary = pathlib.Path(self.root, "pfm")
        self.binary.write_text(FAKE.format(python=sys.executable, root=self.root))
        self.binary.chmod(0o755)
        path = mock.patch.dict(os.environ, PATH=f"{self.root}{os.pathsep}{os.environ['PATH']}")
        path.start()
        self.addCleanup(path.stop)

    def answers(self, **by_call):
        """call_a="..." scripts `pfm chat call a`; pass a dict for targets no keyword can spell."""
        self.script({name.replace("_", " ", 1): answer for name, answer in by_call.items()})

    def script(self, answers):
        pathlib.Path(self.root, "answers.json").write_text(json.dumps(answers))

    def calls(self, without=None):
        logs = (json.loads(log.read_text()) for log in pathlib.Path(self.root, "calls").iterdir())
        return sorted((call for call in logs if call["argv"][1] != without), key=lambda call: call["argv"])

    def raised(self, kind, action, *args, **options):
        """The error the action raises, exactly of that kind."""
        with self.assertRaises(pfm.Error) as caught:
            action(*args, **options)
        self.assertIs(type(caught.exception), kind, str(caught.exception))
        return caught.exception


class List(PfmCase):
    def test_every_chat_and_a_machine_that_could_not_be_read(self):
        down = "mac: unreachable (ssh: connect to host mac port 22: Connection refused)"
        self.script({"ls": listing(
            row("same", "seat:1", dir="~/a", lastPrompt="go", note="lost"), row("same", "seat:2"),
            row("far", "pi:seat:3", machine="pi"),
            failures=[{"machine": "mac", "error": down}], exit=1, err="pi: one row skipped\n")})
        with contextlib.redirect_stderr(io.StringIO()) as shown:
            chats = pfm.list(all=True)
        self.assertEqual([(c.address, c.name, c.machine, c.state, c.dir, c.last_prompt, c.note) for c in chats], [
            ("seat:1", "same", "devbox", "idle", "~/a", "go", "lost"),
            ("seat:2", "same", "devbox", "idle", None, None, None),
            ("pi:seat:3", "far", "pi", "idle", None, None, None)])
        self.assertEqual(chats.failures, [down, "pi: one row skipped"])
        self.assertEqual(shown.getvalue(), f"pfm.list: {down}\npfm.list: pi: one row skipped\n")
        self.assertEqual(self.calls()[0]["argv"], ["chat", "ls", "--all", "--json"])

    def test_this_repository_with_no_chat_is_an_empty_list(self):
        self.answers(ls=listing())
        self.assertEqual((pfm.list(), pfm.list().failures), ([], []))
        self.assertEqual(self.calls()[0]["argv"], ["chat", "ls", "--json"])

    def test_nothing_read_is_never_an_empty_list(self):
        down = "mac: timed out (no answer before the deadline)"
        for name, answer, said in (
            ("machine down", listing(failures=[{"machine": "mac", "error": down}], exit=1),
             f"no chat could be listed: {down}"),
            ("no reason given", listing(exit=1), "no chat could be listed: pfm chat ls exited 1 and did not say why"),
            ("scan failed", {"exit": 1, "err": "pfm chat ls: open index: locked\n"},
             "pfm chat ls printed no JSON object (exit 1): open index: locked"),
            ("nothing printed", {}, "pfm chat ls printed no JSON object (exit 0): exit 0, nothing printed"),
            ("another shape", {"out": '{"rows": []}'},
             "pfm chat ls printed a listing this library cannot read (KeyError('chats'))"),
            ("not an object", {"out": "[]"}, "pfm chat ls printed no JSON object (exit 0): []"),
        ):
            with self.subTest(name):
                self.answers(ls=answer)
                self.assertEqual(str(self.raised(pfm.PfmFailed, pfm.list)), said)

    def test_an_older_pfm_without_addresses(self):
        server = "/home/u/herdr.sock"
        self.script({"ls": listing(row("a", session="cc-1"), row("b", session=server), row("c", machine="?"),
                                   row("(unnamed)", session=server, machine="mac")), "status devbox:cc-1": IDLE})
        chats = pfm.list()
        self.assertEqual([c.address for c in chats], ["devbox:cc-1", "devbox:b", "c", ""])
        states = pfm.status(chats[:1] + chats[3:])
        self.assertEqual(states[chats[0]].state, "idle")
        self.assertEqual(str(states.failed[chats[3]]), "(unnamed): it has no exact address; take it from pfm.list(all=True), or update pfm on mac")


class Read(PfmCase):
    def test_status_of_each_state(self):
        for word, code, alive in (("working", 0, True), ("idle", 0, True), ("blocked", 0, True), ("error", 0, True),
                                  ("dead", 3, False)):
            with self.subTest(word):
                self.answers(status_a={**state(word, model="m", context_pct=12.5, error="e"), "exit": code})
                got = pfm.status("a")
                self.assertEqual((got.name, got.state, got.alive, got.engine, got.model, got.context_pct, got.error),
                                 ("a", word, alive, "cc", "m", 12.5, "e"))

    def test_last_is_the_answer_byte_for_byte(self):
        for name, text in (("lines", "one\n\n  two \n"), ("unicode", "caf\u00e9 \u2713\r\nend"), ("dash", "--json")):
            for chat_state in (IDLE, DEAD):
                with self.subTest(name, state=chat_state["out"]):
                    self.answers(status_a=chat_state, last_a={"out": text + "\n"})
                    self.assertEqual(pfm.last("a"), text)

    def test_each_failure_to_read(self):
        silent = {"err": 'pfm chat last: "a" has not answered yet\n', "exit": 3}
        for name, action, status, last, kind, said in (
            ("no such chat", pfm.last, MISSING, MISSING, pfm.NoSuchChat,
             'a: no chat named "a" -- take the chat from pfm.list(all=True)'),
            ("no such chat", pfm.status, MISSING, {}, pfm.NoSuchChat,
             'a: no chat named "a" -- take the chat from pfm.list(all=True)'),
            ("two of one name", pfm.last, AMBIGUOUS, AMBIGUOUS, pfm.AmbiguousChat,
             'a: "a" matches 2 chats in the roster; address by thread id:\n  thread id 1 (socket s, pane p, name "a")\n'
             '  thread id 2 (socket s, pane q, name "a") -- pass a Chat from pfm.list(all=True), '
             "or one of the thread ids above"),
            ("never answered", pfm.last, IDLE, silent, pfm.NoAnswer,
             'a: "a" has not answered yet -- read it again later'),
            ("dead before it answered", pfm.last, DEAD, silent, pfm.DeadChat,
             'a: "a" has not answered yet -- it cannot act until it is reopened; start another with pfm.new(), '
             "or leave it out"),
            ("empty answer", pfm.last, IDLE, {"out": "\n"}, pfm.NoAnswer,
             "a: its last answer is empty -- read it again later"),
            ("Codex mid-turn", pfm.last, state("working"),
             {"err": 'pfm chat last: chat "a" is mid-turn: no final answer yet\n', "exit": 1}, pfm.StillWriting,
             'a: chat "a" is mid-turn: no final answer yet -- read it again when pfm.status() says idle; '
             ".text holds what it said so far"),
            ("link down", pfm.last, IDLE, {"err": "pfm chat last: mac: unreachable (no route)\n", "exit": 1},
             pfm.PfmFailed, "a: pfm chat last failed (exit 1): mac: unreachable (no route)"),
            ("lookup failed", pfm.status, {"err": "pfm chat: scan: locked\n", "exit": 2}, {}, pfm.PfmFailed,
             "a: pfm chat status failed (exit 2): scan: locked"),
            ("state unread", pfm.last, {"err": "pfm chat status: locked\n", "exit": 1}, {"out": "old\n"},
             pfm.PfmFailed, "a: pfm chat status failed (exit 1): locked"),
            ("no state", pfm.status, {"out": "{}"}, {}, pfm.PfmFailed, "a: pfm chat status printed no state"),
            ("not JSON", pfm.status, {"out": "a\tidle\n"}, {}, pfm.PfmFailed,
             "a: pfm chat status printed no JSON object (exit 0): a\tidle"),
        ):
            with self.subTest(name, action=action.__name__):
                self.answers(status_a=status, last_a=last)
                self.assertEqual(str(self.raised(kind, action, "a")), said)

    def test_text_of_an_open_or_failed_turn_is_no_answer(self):
        for word, kind in (("working", pfm.StillWriting), ("blocked", pfm.StillWriting), ("error", pfm.TurnFailed)):
            with self.subTest(word):
                self.answers(status_a=state(word), last_a={"out": "so far\n"})
                self.assertEqual(self.raised(kind, pfm.last, "a").text, "so far")

    def test_a_turn_that_starts_or_ends_between_the_two_reads(self):
        for name, before, after in (("starts", "idle", "working"), ("ends", "working", "idle")):
            with self.subTest(name):
                self.answers(status_a={**state(before), "then": state(after)}, last_a={"out": "half\n"})
                self.assertEqual(self.raised(pfm.StillWriting, pfm.last, "a").text, "half")

    def test_many_at_once_each_with_its_own_outcome(self):
        chats = [pfm.Chat(f"seat:{n}", "same") for n in range(30)]
        script = {f"{verb} seat:{n}": {**IDLE} if verb == "status" else {"out": f"answer {n}\n"}
                  for n in range(30) for verb in ("status", "last")}
        script["last seat:7"] = script["status seat:7"] = MISSING
        self.script(script)
        answers = pfm.last(chats + chats[:1])
        self.assertEqual(len(answers), 30)
        self.assertEqual([c.address for c in answers.failed], ["seat:7"])
        self.assertIs(type(answers.failed[chats[7]]), pfm.NoSuchChat)
        read = {}
        for chat in answers:
            with contextlib.suppress(pfm.NoSuchChat):
                read[chat.address] = answers[chat]
        self.assertEqual(read, {f"seat:{n}": f"answer {n}" for n in range(30) if n != 7})
        self.assertEqual(answers["seat:3"], "answer 3")
        self.assertIn(chats[7], answers)
        with self.assertRaises(KeyError):
            answers["seat:99"]
        self.assertEqual(len(pfm.status([])), 0)

    def test_many_are_read_side_by_side(self):
        # The door opens once all eight reads stand at it: one at a time, the second would never come.
        with socket.create_server(("127.0.0.1", 0)) as door:
            door.settimeout(60)
            port, arrived = door.getsockname()[1], []

            def open_when_all_stand():
                with contextlib.suppress(TimeoutError):
                    while len(arrived) < 8:
                        arrived.append(door.accept()[0])
                door.close()  # whoever still waits for the door fails instead of hanging
                for one in arrived:
                    one.close()

            keeper = threading.Thread(target=open_when_all_stand)
            keeper.start()
            self.script({f"status {n}": {**IDLE, "door": port} for n in range(8)})
            states = pfm.status(str(n) for n in range(8))
            keeper.join()
        self.assertEqual((len(arrived), len(states.ok)), (8, 8))


class Send(PfmCase):
    def test_any_text_arrives_intact(self):
        for name, text, by_file in (
            ("quotes", "it's \"$HOME\" `id` \\ %s", False), ("lines", "\n one\r\n\ttwo\n\n", False),
            ("dashes", "--force-now", False), ("double dash", "--", False), ("a flag of call", "--file", True),
            ("unicode", "caf\u00e9 \u2713 \U0001f600", False),
            ("longest argument", "x" * 100_000, False), ("one byte more", "x" * 100_001, True),
            ("large", "a 'b'\n" * 200_000, True),
        ):
            with self.subTest(name):
                for old in pathlib.Path(self.root, "calls").iterdir():
                    old.unlink()
                self.script({"call -a": {"out": "delivered\n"}, "new b": {"out": "cc\tb\tcc-9\tnamed\tlisted\n"}})
                pfm.call("-a", text)
                pfm.new("b", text)
                call, new = self.calls(without="ls")
                if by_file:
                    # assertTrue: a failing diff of a large text costs gigabytes
                    self.assertTrue(call["body"] == text and call["argv"][-2:] == ["--", "-a"], call["argv"][:3])
                else:
                    self.assertTrue(call["argv"] == ["chat", "call", "--", "-a", text], call["argv"][:3])
                if by_file and text != "--file":
                    self.assertTrue(new["body"] == text and new["argv"][-1] == "--", new["argv"][:3])
                else:
                    self.assertTrue(new["argv"] == ["chat", "new", "--name", "b", "--", text], new["argv"][:3])
                self.assertEqual((call["stdin"], new["stdin"]), ("", ""))

    def test_a_dead_chat_only_stores_the_message(self):
        report = "called RESUME user turn 1 (parent 2) into session 3 \u2014 answered on next reopen; backup: b"
        for out, live, shown in (
            ("delivered to a\n--- proof\n", True, ""),
            (report + "\n", False, "pfm.call: a is dead: it reads the message only when somebody reopens it\n"),
            (
                "queued to a: the receiver is not running; it gets the message when it is resumed\n", False,
                "pfm.call: a is dead: it reads the message only when somebody reopens it\n",
            ),
        ):
            with self.subTest(out=out), contextlib.redirect_stderr(io.StringIO()) as stderr:
                self.answers(call_a={"out": out})
                self.assertEqual(pfm.call("a", "go"), pfm.Receipt(out.strip(), live))
                self.assertEqual(stderr.getvalue(), shown)

    def test_each_failure_to_send(self):
        again = " -- check the chat with pfm.status() and pfm.last() before sending again"
        for name, answer, text, kind, said in (
            ("not delivered", {"err": "composer never took it\n--- delivery proof (FAILED): target pane tail ---\n>\n"
                                      "--- end delivery proof ---\n", "exit": 6}, "go", pfm.NotDelivered,
             "a: composer never took it" + again),
            ("host refused", {"err": "host refused at cli.call: no pane\n", "exit": 10}, "go", pfm.NotDelivered,
             "a: host refused at cli.call: no pane" + again),
            ("dead", {"err": '"a" is dead (engine cx, session 1); revive it with: pfm chat open a\n', "exit": 3}, "go",
             pfm.DeadChat, 'a: "a" is dead (engine cx, session 1); revive it with: pfm chat open a -- it cannot act '
                           "until it is reopened; start another with pfm.new(), or leave it out"),
            ("too long for a link", {"err": "pfm chat call: --file names a file on this machine and does not cross a "
                                            "link; pass the message text\n", "exit": 2}, "x" * 100_001,
             pfm.NotDelivered, "a: 100001 bytes are too long to reach a chat on a linked machine; put the text in a "
                               "file there and send its path" + again),
            ("no report", {}, "go", pfm.PfmFailed, "a: pfm chat call reported no delivery"),
        ):
            with self.subTest(name):
                self.answers(call_a=answer)
                self.assertEqual(str(self.raised(kind, pfm.call, "a", text)), said)

    def test_a_broadcast_names_who_got_it_and_who_did_not(self):
        chats = [pfm.Chat("seat:1", "same"), pfm.Chat("seat:2", "same"), "a"]
        took = {"out": "delivered\n"}
        self.script({"call seat:1": took, "call seat:2": took, "call a": took})
        self.assertEqual(pfm.call(chats, "go").ok, {chat: pfm.Receipt("delivered", True) for chat in chats})
        self.script({"call seat:1": took, "call seat:2": {"err": "busy\n", "exit": 6}, "call a": MISSING})
        error = self.raised(pfm.SomeFailed, pfm.call, chats, "go")
        self.assertEqual(error.ok, {chats[0]: pfm.Receipt("delivered", True)})
        self.assertEqual({chat: type(failed) for chat, failed in error.failed.items()},
                         {chats[1]: pfm.NotDelivered, "a": pfm.NoSuchChat})
        self.assertEqual(
            str(error), "call failed for 2 of 3 chats:\n"
            "  same (seat:2): busy -- check the chat with pfm.status() and pfm.last() before sending again\n"
            '  a: no chat named "a" -- take the chat from pfm.list(all=True)\n'
            "it succeeded for: same (seat:1); repeat it for the failed ones only")

    def test_kill(self):
        killed = "killed 1\tclosing pane %1 on socket cc-1"
        self.script({"kill mac:a": {"out": killed + "\n"}, "kill b": MISSING})
        self.assertEqual(pfm.kill("mac:a"), killed)
        self.assertEqual(self.raised(pfm.SomeFailed, pfm.kill, ["mac:a", "b"]).ok, {"mac:a": killed})
        self.answers(kill_a={"out": "killed 1\tde-listed only, no live pane closed\n",
                             "err": "pfm chat kill: 1 is live but carries no tmux address (socket \"\" pane \"\") "
                                    "\u2014 recording the kill without closing it\n"})
        self.assertEqual(str(self.raised(pfm.PfmFailed, pfm.kill, "a")),
                         "a: it may still be running: 1 is live but carries no tmux address (socket \"\" pane \"\") "
                         "\u2014 recording the kill without closing it")

    def test_misuse_is_refused_before_pfm_runs(self):
        self.script({})
        for name, kind, act in (
            ("blank message", ValueError, lambda: pfm.call("a", " \n")),
            ("NUL in a message", ValueError, lambda: pfm.call(["a", "b"], "x\0y")),
            ("no message", TypeError, lambda: pfm.call("a", None)), ("no chat", TypeError, lambda: pfm.status(None)),
            ("empty chat", ValueError, lambda: pfm.kill("")), ("nested chats", TypeError, lambda: pfm.last([["a"]])),
            ("an empty chat among several", ValueError, lambda: pfm.kill(["a", " "])),
            ("NUL in one of several chats", ValueError, lambda: pfm.call(["a", "b\0"], "go")),
            ("wait for nothing", ValueError, lambda: pfm.new("a", wait=5)),
            ("wait forever", ValueError, lambda: pfm.new("a", "go", wait=0)),
        ):
            with self.subTest(name), self.assertRaises(kind):
                act()
        self.assertEqual(self.calls(), [])


    def test_no_more_than_the_cap_run_side_by_side(self):
        chats = [f"c{n}" for n in range(20)]
        self.script({f"kill {chat}": {"out": "killed\n"} for chat in chats})
        with mock.patch.object(pfm, "ThreadPoolExecutor", wraps=pfm.ThreadPoolExecutor) as pool:
            self.assertEqual(len(pfm.kill(chats).ok), 20)
        self.assertEqual(pool.call_args_list, [mock.call(16)])


class New(PfmCase):
    tmux = "cc\tb\tcc-1-2\tnamed\tlisted\n"
    herdr = "cc\tb\therdr\t/run/herdr.sock\tw1:p2\tstarting\n"

    def test_every_option_reaches_pfm(self):
        self.script({"new b": {"out": "the answer\n", "err": "note\n" + self.tmux}})
        chat = pfm.new("b", "go", engine="cx", model="m", effort="high", cwd=pathlib.Path("/w"), account=2, wait=1.5)
        self.assertEqual(chat, pfm.Chat("cc-1-2", "b", answer="the answer"))
        self.assertEqual(self.calls(without="ls")[0]["argv"], [
            "chat", "new", "--name", "b", "--engine", "cx", "--model", "m", "--effort", "high", "--account", "2",
            "--cwd", "/w", "--timeout", "2", "--await", "--", "go"])

    def test_the_address_of_the_started_chat(self):
        old, far = row("b", "seat:1"), row("b", "mac:seat:2", machine="mac")
        for name, asked, report, before, after, want in (
            ("its own tmux server", "b", self.tmux, [], [], ("cc-1-2", "b", None)),
            ("on a linked machine", "mac:b", self.tmux, [], [], ("mac:cc-1-2", "b", "mac")),
            ("a Herdr seat", "b", self.herdr, [], [old], ("seat:1", "b", "devbox")),
            ("beside one of its name", "b", self.herdr, [old], [old, row("b", "seat:3")], ("seat:3", "b", "devbox")),
            ("a linked Herdr seat", "mac:b", self.herdr, [old], [old, far], ("mac:seat:2", "b", "mac")),
            ("unlisted beside an older one", "b", self.herdr, [old], [old], ("", "b", None)),
            ("two new of its name", "b", self.herdr, [], [old, row("b", "seat:3")], ("", "b", None)),
            ("not listed yet", "b", self.herdr, [], [], ("b", "b", None)),
        ):
            with self.subTest(name):
                self.script({"new " + asked: {"out": report}, "ls": {**listing(*before), "then": listing(*after)}})
                chat = pfm.new(asked)
                self.assertEqual((chat.address, chat.name, chat.machine), want)
        with self.subTest("the listing ahead of it failed"):
            self.script({"new b": {"out": self.herdr}, "ls": {"exit": 1, "then": listing(old)}})
            self.assertEqual(pfm.new("b").address, "")

    def test_each_failure_to_start(self):
        born = pfm.Chat("cc-1-2", "b")
        for name, answer, wait, kind, chat, text, said in (
            ("timed out", {"out": "so far\n", "err": self.tmux + "pfm chat new: b: no answer in 5s (working)\n",
                           "exit": 5}, 5, pfm.TimedOut, born, "so far",
             "b (cc-1-2): b: no answer in 5s (working) -- it may still be working: read pfm.last() of the chat later, "
             "do not send again"),
            ("prompt not delivered", {"out": self.tmux, "err": "pfm chat new: b never recorded the prompt\n",
                                      "exit": 6}, None, pfm.NotDelivered, born,
             "pfm chat new: b never recorded the prompt",
             "b (cc-1-2): b never recorded the prompt -- check the chat with pfm.status() and pfm.last() "
             "before sending again"),
            ("model refused", {"out": self.tmux, "err": "pfm chat new: b's first turn ended on an API error\n",
                               "exit": 8}, None, pfm.TurnFailed, born,
             "pfm chat new: b's first turn ended on an API error",
             "b (cc-1-2): b's first turn ended on an API error -- the model server refused the turn; "
             "send the message again later"),
            ("died", {"out": self.tmux, "err": "pfm chat new: b received its prompt and died before replying\n",
                      "exit": 3}, None, pfm.DeadChat, born,
             "pfm chat new: b received its prompt and died before replying",
             "b (cc-1-2): b received its prompt and died before replying -- it cannot act until it is reopened; "
             "start another with pfm.new(), or leave it out"),
            ("answer of another message", {"out": "theirs\n", "err": self.tmux, "exit": 7}, 5, pfm.Error, born,
             "theirs\n",
             "b (cc-1-2): it answered, but another message reached it meanwhile; .text may answer that one"),
            ("empty answer", {"out": "\n", "err": self.tmux}, 5, pfm.NoAnswer, born, self.tmux,
             "b (cc-1-2): pfm chat new --await printed no answer -- read it again later"),
            ("bad account", {"err": "pfm chat new: requested Claude account 9 is not in the configured roster\n",
                             "exit": 2}, None, pfm.PfmFailed, "b",
             "pfm chat new: requested Claude account 9 is not in the configured roster",
             "b: pfm chat new failed (exit 2): requested Claude account 9 is not in the configured roster"),
            ("no report", {}, None, pfm.PfmFailed, "b", "",
             "b: pfm chat new did not say which chat it started; look for it in pfm.list(all=True)"),
        ):
            with self.subTest(name):
                self.answers(new_b=answer)
                error = self.raised(kind, pfm.new, "b", "go", wait=wait)
                self.assertEqual((error.chat, error.text, str(error)), (chat, text, said))

    def test_a_long_prompt_does_not_cross_a_link(self):
        self.script({"new mac:b": {"err": "pfm chat new: read prompt file: open BODY: no such file\n", "exit": 2}})
        self.assertEqual(
            str(self.raised(pfm.NotDelivered, pfm.new, "mac:b", "x" * 100_001)),
            "mac:b: 100001 bytes are too long to reach a chat on a linked machine; put the text in a file there and "
            "send its path -- check the chat with pfm.status() and pfm.last() before sending again")


class Binary(PfmCase):
    def test_a_pfm_that_cannot_answer(self):
        read = [("list", pfm.list), ("status", lambda: pfm.status("a")), ("last", lambda: pfm.last("a")),
                ("call", lambda: pfm.call("a", "go")), ("kill", lambda: pfm.kill("a")), ("new", lambda: pfm.new("a"))]
        crash = {"signal": 9, "out": "half"}
        panic = {"err": "panic: nil map\n\ngoroutine 1 [running]:\n", "exit": 2}
        for action, act in read:
            for name, answer in (("killed", crash), ("panicked", panic), ("unknown exit", {"exit": 97})):
                with self.subTest(name, action=action):
                    verb = "ls" if action == "list" else action + " a"
                    self.script({verb: answer, "status a": answer})
                    self.raised(pfm.PfmFailed, act)
            with self.subTest("not executable", action=action):
                self.binary.chmod(0o644)
                with mock.patch.dict(os.environ, PATH=self.root):
                    self.assertEqual(str(self.raised(pfm.PfmFailed, act)).partition("could not be started")[1],
                                     "could not be started")
                self.binary.chmod(0o755)
            with self.subTest("missing", action=action), mock.patch.dict(os.environ, PATH=self.root + "/calls"):
                self.assertEqual(str(self.raised(pfm.PfmFailed, act)).removeprefix("a: "),
                                 "there is no pfm on PATH; install it, or put its directory on PATH")

    def test_a_read_that_never_ends_times_out(self):
        self.answers(status_a={"hang": True})
        with mock.patch.object(pfm, "_READ_LIMIT", 0.1):
            self.assertEqual(self.raised(pfm.TimedOut, pfm.status, "a").chat, "a")

    def test_the_documented_script(self):
        """The module's own example, as an agent sends it, from the checkout whose pfm/ folder shares the name."""
        lines = pfm.__doc__.splitlines()
        start = next(n for n, line in enumerate(lines) if line.strip() == "import pfm")
        script = "\n".join(line[2:] for line in lines[start:lines.index("  PY")])
        self.script({"ls": listing(row("one", "seat:1"), row("two", "seat:2")), "status seat:1": IDLE,
                     "last seat:1": {"out": "done\n"}, "status seat:2": MISSING, "last seat:2": MISSING})

        def run(source, *how):
            return subprocess.run([sys.executable, *(how or ["-"])], input=source, text=True, capture_output=True,
                                  check=False, cwd=HERE.parent.parent, env={**os.environ, "PYTHONPATH": str(HERE)})

        done = run(script)
        self.assertEqual((done.stdout, done.stderr, done.returncode), (
            'one | done\ntwo | two (seat:2): no chat named "a" -- take the chat from pfm.list(all=True)\n', "", 0))
        self.assertEqual(run("import pfm\npfm.last('seat:2')").stderr.splitlines()[-1],
                         'pfm.NoSuchChat: seat:2: no chat named "a" -- take the chat from pfm.list(all=True)')
        reads_on = run("the script's own input", "-c", "import pfm, sys; pfm.list(); print(sys.stdin.read())")
        self.assertEqual(reads_on.stdout, "the script's own input\n")


if __name__ == "__main__":
    unittest.main()
