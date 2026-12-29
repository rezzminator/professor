"""The plugin checks' one way to read a file: what cannot be read or parsed raises CouldNotLook naming it."""

from __future__ import annotations

import json
from pathlib import Path


class CouldNotLook(Exception):
    pass


def read(path: Path) -> str:
    try:
        return path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as err:
        raise CouldNotLook(f"{path}: {err}") from err


def read_json(path: Path) -> dict:
    try:
        data = json.loads(read(path))
    except json.JSONDecodeError as err:
        raise CouldNotLook(f"{path}: {err}") from err
    if not isinstance(data, dict):
        raise CouldNotLook(f"{path}: not a JSON object")
    return data
