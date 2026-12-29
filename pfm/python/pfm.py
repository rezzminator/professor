"""Read and drive pfm's chats from one Python script; only what the script prints comes back.

  PYTHONPATH={clone}/pfm/python python3 - <<'PY'
  import pfm
  chats = [c for c in pfm.list(all=True) if c.state == "idle"]
  answers = pfm.last(chats)                      # read side by side
  for c in chats:
      try: print(c.name, "|", answers[c][:200])
      except pfm.Error as e: print(c.name, "|", e)
  PY

list(all=False)   the live chats of this directory's repository, or of every one, linked machines too.
                  A list of Chat; .failures holds one line per machine or chat that could not be read,
                  each also written to stderr. Raises when nothing could be read.
status(chat)      Status: state (working, idle, blocked, error, dead), alive, idle_seconds, engine,
                  model, cwd, session_id, context_pct, last (one cut line), error. Dead is a state here.
last(chat)        the last finished answer, whole, as str; a dead chat's too.
call(chat, text)  send a message: Receipt with text (pfm's report) and live; live False means the chat
                  is dead and reads the message only when somebody reopens it.
kill(chat)        kill the chat for good and close it; pfm's report as str.
new(name, prompt=None, *, engine=None, model=None, effort=None, cwd=None, account=None, wait=None)
                  start a chat: Chat. engine cc, cx or ox; wait=SECONDS waits for the first answer, in
                  .answer. name "mac:builder" starts it on the linked machine mac. A Herdr chat that cannot be told
                  from a namesake comes with address "": take it from list().

chat is a Chat (address, name, machine, state, dir, last_prompt, note, answer) or a string pfm takes:
a name, an id, "mac:builder". Prefer the Chat: its address stays exact when two chats share a name.
status, last, call and kill also take several chats, run them side by side and return Results:
r[chat] is that chat's result or raises its error; r.ok and r.failed are dicts by chat. call and kill
raise SomeFailed, with the same .ok and .failed, when any failed.

Every failure is a pfm.Error; .chat is whose, .text what pfm printed, .exit its exit code:
  NoSuchChat     nothing answers to it          AmbiguousChat  several do
  DeadChat       it is not running              NoAnswer       it has not answered yet
  StillWriting   its turn is not over; .text is what it said so far
  TimedOut       no answer in time; after new(wait=...) .chat is the started Chat
  NotDelivered   the message or prompt did not arrive
  TurnFailed     its turn ended on a model error
  SomeFailed     some of several failed         PfmFailed      pfm is missing, broken or refused
"""

from __future__ import annotations

import builtins
import collections.abc
import json
import math
import os
import re
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, replace

__all__ = [
    "list", "status", "last", "call", "kill", "new", "Chat", "Status", "Receipt", "Results", "Error", "NoSuchChat",
    "AmbiguousChat", "DeadChat", "NoAnswer", "StillWriting", "TimedOut", "NotDelivered", "TurnFailed", "SomeFailed",
    "PfmFailed",
]

_AT_ONCE = 16  # chats worked on side by side: each pfm process scans the whole fleet, more only queue for the cores
_READ_LIMIT = 120  # seconds one read may take before pfm counts as hung; pfm bounds its own link calls at 15
_ARGUMENT_LIMIT = 100_000  # bytes; Linux refuses one argument of 128 KiB, and a longer text goes through a file
_UNNAMED = "(unnamed)"  # what pfm lists for a chat with no name; no verb takes it


class Error(Exception):
    """A chat action that failed: chat is whose, text what pfm printed, exit pfm's exit code."""

    hint = ""

    def __init__(self, said, chat=None, text="", exit=None):
        super().__init__(": ".join(part for part in (_named(chat), said) if part) +
                         (f" -- {self.hint}" if self.hint else ""))
        self.chat, self.text, self.exit = chat, text, exit


class NoSuchChat(Error):
    """Nothing answers to that name, id or address."""
    hint = "take the chat from pfm.list(all=True)"


class AmbiguousChat(Error):
    """Several chats answer to that name."""
    hint = "pass a Chat from pfm.list(all=True), or one of the thread ids above"


class DeadChat(Error):
    """The chat is not running."""
    hint = "it cannot act until it is reopened; start another with pfm.new(), or leave it out"


class NoAnswer(Error):
    """The chat has not answered yet."""
    hint = "read it again later"


class StillWriting(Error):
    """The chat's turn is not over; text is what it said so far."""
    hint = "read it again when pfm.status() says idle; .text holds what it said so far"


class TimedOut(Error):
    """No answer came in time."""
    hint = "it may still be working: read pfm.last() of the chat later, do not send again"


class NotDelivered(Error):
    """The message or prompt did not arrive."""
    hint = "check the chat with pfm.status() and pfm.last() before sending again"


class TurnFailed(Error):
    """The chat's turn ended on a model error."""
    hint = "the model server refused the turn; send the message again later"


class PfmFailed(Error):
    """pfm is missing, broken, or refused the request."""


class SomeFailed(Error):
    """Some of several chats failed: ok maps the others to their results, failed these to their errors."""

    def __init__(self, action, results):
        self.ok, self.failed = results.ok, results.failed
        done = ", ".join(map(_named, self.ok)) or "none"
        super().__init__(f"{action} failed for {len(self.failed)} of {len(results)} chats:\n  " +
                         "\n  ".join(str(error) for error in self.failed.values()) +
                         f"\nit succeeded for: {done}; repeat it for the failed ones only")


@dataclass(frozen=True)
class Chat:
    """One chat; str(chat) is its address, which every action takes."""
    address: str
    name: str
    machine: str | None = None
    state: str | None = None
    dir: str | None = None
    last_prompt: str | None = None
    note: str | None = None
    answer: str | None = None

    def __str__(self):
        return self.address or self.name


@dataclass(frozen=True)
class Status:
    """What a chat is doing."""
    name: str
    state: str
    idle_seconds: int = 0
    engine: str = ""
    model: str = ""
    cwd: str = ""
    session_id: str = ""
    context_pct: float = 0
    last: str = ""
    error: str = ""

    @property
    def alive(self):
        return self.state in ("working", "idle", "blocked", "error")


@dataclass(frozen=True)
class Receipt:
    """A delivered message: pfm's report, and whether a running chat took it."""
    text: str
    live: bool


class Chats(builtins.list):
    """The chats listed; failures holds one line per machine or chat that could not be read."""

    failures: builtins.list


class Results(collections.abc.Mapping):
    """One result per chat: results[chat] returns it or raises that chat's error."""

    def __init__(self, outcomes):
        self._outcomes = {_key(chat): (chat, outcome) for chat, outcome in outcomes}
        self.ok = {chat: got for chat, got in outcomes if not isinstance(got, Error)}
        self.failed = {chat: got for chat, got in outcomes if isinstance(got, Error)}

    def __getitem__(self, chat):
        outcome = self._outcomes[_key(chat)][1]
        if isinstance(outcome, Error):
            raise outcome
        return outcome

    def __contains__(self, chat):
        return _key(chat) in self._outcomes

    def __iter__(self):
        return (chat for chat, _ in self._outcomes.values())

    def __len__(self):
        return len(self._outcomes)

    def __repr__(self):
        return f"Results(ok={self.ok!r}, failed={self.failed!r})"


def list(all=False):
    """The live chats of this directory's repository, or with all=True of every one."""
    code, out, err = _pfm("ls", *(["--all"] if all else []), "--json", limit=_READ_LIMIT)
    listing = _object(out, "ls", code, err)
    try:
        chats = Chats(_listed(row) for row in listing["chats"])
        chats.failures = [failure["error"] for failure in listing["failures"] or []] + err.splitlines()
    except (KeyError, TypeError) as error:
        raise PfmFailed(f"pfm chat ls printed a listing this library cannot read ({error!r})", text=out) from error
    if code and not chats.failures:
        chats.failures = [f"pfm chat ls exited {code} and did not say why"]
    if code and not chats:
        raise PfmFailed("no chat could be listed: " + "; ".join(chats.failures), text=err or out, exit=code)
    for failure in chats.failures:
        print(f"pfm.list: {failure}", file=sys.stderr)
    return chats


def status(chat):
    """The chat's Status; several chats: Results."""
    return _status(chat) if _one(chat) else _each(_status, chat)


def last(chat):
    """The chat's last finished answer; several chats: Results."""
    return _last(chat) if _one(chat) else _each(_last, chat)


def call(chat, text):
    """Send the chat a message; several chats: Results, or SomeFailed."""
    _check_text(text, "message")
    if _one(chat):
        return _call(chat, text)
    return _all_or_raise("call", _each(lambda each: _call(each, text), chat))


def kill(chat):
    """Kill the chat and close it; several chats: Results, or SomeFailed."""
    return _kill(chat) if _one(chat) else _all_or_raise("kill", _each(_kill, chat))


def new(name, prompt=None, *, engine=None, model=None, effort=None, cwd=None, account=None, wait=None):
    """Start a chat and give it the prompt; wait=SECONDS also waits for its first answer."""
    _check_text(name, "name")
    if prompt is not None:
        _check_text(prompt, "prompt")
    if wait is not None and (prompt is None or not 0 < wait < math.inf):
        raise ValueError("wait takes a positive number of seconds, and a prompt to wait on")
    options = {"name": name, "engine": engine, "model": model, "effort": effort, "account": account,
               "cwd": None if cwd is None else os.fspath(cwd),
               "timeout": None if wait is None else math.ceil(wait)}
    args = [word for key, value in options.items() if value is not None for word in (f"--{key}", str(value))]
    if wait is not None:
        args.append("--await")
    try:  # a Herdr birth reports no address: the one the listing gains is the new chat's
        before = list(all=True)
    except Error:
        before = None
    if prompt is None:
        code, out, err = _pfm("new", *args, chat=name)
    else:
        code, out, err = _pfm_text("new", args, "--prompt-file", [], prompt, name)
    chat = _born(name, err if wait is not None else out, before)
    if code:
        report = "\n".join(line for line in err.splitlines() if not _born_fields(name, line))
        raise _refused("new", chat or name, code, out if wait is not None else "", report)
    if chat is None:
        raise PfmFailed("pfm chat new did not say which chat it started; look for it in pfm.list(all=True)",
                        name, out + err, code)
    if wait is None:
        return chat
    if not out.strip():
        raise NoAnswer("pfm chat new --await printed no answer", chat, err, code)
    return replace(chat, answer=_line_cut(out))


def _status(chat):
    code, out, err = _pfm("status", "--json", "--", _address(chat), chat=chat, limit=_READ_LIMIT)
    if code not in (0, 3) or (code == 3 and not out.strip()):
        raise _refused("status", chat, code, out, err)
    row = _object(out, "status", code, err, chat)
    if not isinstance(row.get("state"), str) or not row["state"]:
        raise PfmFailed("pfm chat status printed no state", chat, out + err, code)
    fields = {key: row[key] for key in Status.__dataclass_fields__ if row.get(key) is not None}
    return Status(**{"name": str(chat), **fields})


def _last(chat):
    # pfm's last also prints what a working chat said mid-turn, and only the state tells the two apart: it is read
    # before and after, one by one, so a turn that starts or ends around the answer shows in one of the two.
    before = _status(chat)
    code, out, err = _pfm("last", "--", _address(chat), chat=chat, limit=_READ_LIMIT)
    if code == 3:  # pfm's exit for a chat that never answered, running or dead
        raise (NoAnswer if before.alive else DeadChat)(_said(err, out, code), chat, err, code)
    if code == 1 and "mid-turn" in err:
        raise StillWriting(_said(err, out, code), chat, _line_cut(out), code)
    if code:
        raise _refused("last", chat, code, out, err)
    after, text = _status(chat), _line_cut(out)
    state = before if before.state in ("working", "blocked") else after
    if state.state in ("working", "blocked"):
        raise StillWriting(f"it is {state.state}, its answer is not finished", chat, text, code)
    if state.state == "error":
        raise TurnFailed(f"its last turn ended on an error ({state.error or 'pfm names none'})", chat, text, code)
    if not text.strip():
        raise NoAnswer("its last answer is empty", chat, text, code)
    return text


def _call(chat, text):
    address = _address(chat)
    code, out, err = _pfm_text("call", [], "--file", [address], text, chat)
    if code:
        raise _refused("call", chat, code, out, err)
    if not out.strip():
        raise PfmFailed("pfm chat call reported no delivery", chat, err, code)
    # "called RESUME" is an older linked pfm's report: it resumes a dead chat instead of queueing for it.
    live = not (out.startswith("called RESUME") or "the receiver is not running" in out.partition("\n")[0])
    if not live:
        print(f"pfm.call: {chat} is dead: it reads the message only when somebody reopens it", file=sys.stderr)
    return Receipt(out.strip(), live)


def _kill(chat):
    code, out, err = _pfm("kill", "--", _address(chat), chat=chat)
    if code:
        raise _refused("kill", chat, code, out, err)
    if "without closing it" in err or not out.strip():
        raise PfmFailed(f"it may still be running: {_said(err, out, code)}", chat, out + err, code)
    return out.strip()


def _one(chat):
    if chat is None or isinstance(chat, (bytes, dict)):
        raise TypeError(f"a chat is a Chat or a string, not {type(chat).__name__}")
    if isinstance(chat, str) and (not chat.strip() or "\0" in chat):
        raise ValueError("the chat is an empty string or holds a NUL character")
    return isinstance(chat, (str, Chat))


def _each(action, chats):
    """action on every chat side by side, a chat given twice once; one chat's Error is its outcome."""
    chats = builtins.list(chats)
    for chat in chats:
        if not _one(chat):
            raise TypeError(f"several chats are one flat list of Chat or strings; it holds a {type(chat).__name__}")
    chats = builtins.list({_key(chat): chat for chat in chats}.values())

    def outcome(chat):
        try:
            return chat, action(chat)
        except Error as error:
            return chat, error

    with ThreadPoolExecutor(min(_AT_ONCE, len(chats)) or 1) as pool:
        return Results(builtins.list(pool.map(outcome, chats)))


def _all_or_raise(action, results):
    if results.failed:
        raise SomeFailed(action, results)
    return results


def _named(chat):
    """The chat as an error names it: its name for the reader, its address to act on."""
    if isinstance(chat, Chat) and chat.address and chat.name != chat.address:
        return f"{chat.name} ({chat.address})"
    return str(chat or "")


def _key(chat):
    """What tells one chat from another in Results: its address, or a Chat without one itself."""
    return getattr(chat, "address", chat) or chat


def _address(chat):
    address = chat.address if isinstance(chat, Chat) else chat
    if address:
        return address
    where = f" on {chat.machine}" if chat.machine else ""
    raise PfmFailed(f"it has no exact address; take it from pfm.list(all=True), or update pfm{where}", chat)


def _check_text(text, what):
    if not isinstance(text, str):
        raise TypeError(f"the {what} is a string, not {type(text).__name__}")
    if not text.strip() or "\0" in text:
        raise ValueError(f"the {what} is empty or holds a NUL character")


def _listed(row):
    machine, name, session = row["machine"], row["name"], row["session"]
    address = row.get("address")
    if not address:  # a pfm older than the address field: its session may be the socket many chats share
        address = session if session and "/" not in session else name
        address = "" if address == _UNNAMED else address if machine == "?" else f"{machine}:{address}"
    return Chat(address, name, machine, row["state"], row.get("dir"), row.get("lastPrompt"), row.get("note"))


def _born_fields(name, line):
    """The fields of the line `chat new` reports a started chat on, else None: engine, name, tmux socket or `herdr`."""
    fields = line.split("\t")
    if len(fields) < 5 or not fields[1]:
        return None
    return fields if name == fields[1] or name.endswith(":" + fields[1]) else None


def _born(name, report, before):
    """The chat a `chat new` report names, else None; before is the listing read ahead of it, None if unread."""
    fields = next(filter(None, (_born_fields(name, line) for line in report.splitlines())), None)
    if fields is None:
        return None
    label, socket = fields[1:3]
    prefix = name.removesuffix(label)  # "", or "mac:" for a chat started on the linked machine mac
    machine = prefix[:-1] or None
    if socket != "herdr":
        return Chat(prefix + socket, label, machine)
    if before is None:  # nothing tells the new chat from an older one of its name: give it no address to act on
        return Chat("", label, machine)

    def named(chats):
        return [chat for chat in chats if chat.name == label and machine in (None, chat.machine)]

    older = {chat.address for chat in named(before)}
    try:
        now = list(all=True)
    except Error:
        now = []
    gained = [chat for chat in named(now) if chat.address and chat.address not in older]
    if len(gained) == 1:
        return gained[0]
    return Chat("" if older or gained else name, label, machine)


def _pfm_text(verb, flags, file_flag, words, text, chat):
    """pfm chat verb with text as its last argument, or through a file where an argument cannot carry it."""
    if len(text.encode()) <= _ARGUMENT_LIMIT and text != file_flag:
        return _pfm(verb, *flags, "--", *words, text, chat=chat)
    with tempfile.NamedTemporaryFile(prefix="pfm-", suffix=".txt") as body:
        body.write(text.encode())
        body.flush()
        code, out, err = _pfm(verb, *flags, file_flag, body.name, "--", *words, chat=chat)
    if code and (body.name in err or "does not cross a link" in err):
        raise NotDelivered(f"{len(text.encode())} bytes are too long to reach a chat on a linked machine; "
                           "put the text in a file there and send its path", chat, err, code)
    return code, out, err


def _pfm(verb, *args, chat=None, limit=None):
    """Run `pfm chat verb args`, the pfm first on PATH: exit code, stdout, stderr."""
    try:  # no stdin: it is the running script
        done = subprocess.run(["pfm", "chat", verb, *args], stdin=subprocess.DEVNULL, capture_output=True,
                              timeout=limit)
    except subprocess.TimeoutExpired as error:
        raise TimedOut(f"pfm chat {verb} did not finish in {limit} seconds", chat) from error
    except FileNotFoundError as error:
        raise PfmFailed("there is no pfm on PATH; install it, or put its directory on PATH", chat) from error
    except OSError as error:
        raise PfmFailed(f"pfm could not be started: {error}", chat) from error
    return done.returncode, done.stdout.decode(errors="replace"), done.stderr.decode(errors="replace")


def _refused(verb, chat, code, out, err):
    """The error an exit code of `pfm chat verb` stands for."""
    said = _said(err, out, code)
    if code == 2 and re.search(r"^ambiguous |matches \d+ chats|: ambiguous ", err, re.M):
        kind = AmbiguousChat
    else:
        kind = {3: DeadChat, 4: NoSuchChat, 5: TimedOut, 6: NotDelivered, 8: TurnFailed, 10: NotDelivered}.get(code)
    if kind:
        return kind(said, chat, out.strip() or err, code)
    if code == 7:
        return Error("it answered, but another message reached it meanwhile; .text may answer that one", chat,
                     out, code)
    return PfmFailed(f"pfm chat {verb} failed (exit {code}): {said}", chat, err or out, code)


def _said(err, out, code):
    """pfm's own words, without its command prefix and the screen it quotes as proof."""
    words = (err.strip() or out.strip()).split("\n--- delivery proof")[0]
    return re.sub(r"^pfm chat(?: \w+)?: ", "", words, flags=re.M) or f"exit {code}, nothing printed"


def _object(out, verb, code, err, chat=None):
    try:
        value = json.loads(out)
    except ValueError:
        value = None
    if not isinstance(value, dict):
        raise PfmFailed(f"pfm chat {verb} printed no JSON object (exit {code}): {_said(err, out, code)[:500]}",
                        chat, out + err, code)
    return value


def _line_cut(out):
    return out.removesuffix("\n")
