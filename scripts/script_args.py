# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

"""Checks of what the Python scripts here are given on their command line.

They read, write and empty the paths they are given, and hand some of them to
other programs. A wrong one (a typing error, an unset variable, a line an
agent made up) must not take them to the rest of the machine, so
allowed_path() resolves a path and refuses it outside the directories the
scripts work in: the checkout, the working directory, the system's temporary
directory and the runner's (RUNNER_TEMP). For a file elsewhere, run the script
from its directory. A refusal says so on stderr and exits 2, as argparse does
for a bad argument.

Each check returns the value it checked: use that one, never the argument.
Not a program. Standard library only.
"""

import os
import re
import sys
import tempfile

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")

VERSION = re.compile(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)", re.ASCII)
COMMIT = re.compile(r"[0-9a-f]{40}")
# A path no program reads as an option: it opens with a separator, or with a
# drive on Windows. No control character: it could not be shown on one line.
ABSOLUTE = re.compile(r"([A-Za-z]:)?[/\\][^\x00-\x1f\x7f]*")


def matched(pattern, value):
    """value, if it is text that pattern matches whole; else None."""
    match = pattern.fullmatch(value) if isinstance(value, str) else None
    return match.group(0) if match else None


def refusal(message):
    """Say why an argument is refused, under the script's name; returns the
    exit status."""
    script = os.path.splitext(os.path.basename(sys.argv[0]))[0]
    print(f"{script}: {message}", file=sys.stderr)
    return 2


def absolute_path(path):
    """path made absolute, which a command can be given."""
    checked = matched(ABSOLUTE, os.path.abspath(path))
    if checked is None:
        sys.exit(refusal(f"{path!r} has a control character"))
    return checked


def real(directory):
    """directory with its links resolved (/tmp and /var are links on macOS),
    without the separator a root ends in: one more is added to compare."""
    return os.path.realpath(directory).rstrip(os.sep)


def allowed_path(path):
    """path with its links resolved, in one of the directories the scripts
    work in."""
    resolved = absolute_path(os.path.realpath(path))
    checkout, working = real(ROOT), real(os.getcwd())
    temporary = real(tempfile.gettempdir())
    runner = real(os.environ.get("RUNNER_TEMP") or temporary)
    # Written out, not a loop over the four, and with startswith: SonarCloud
    # follows the value through this form (pythonsecurity:S8707).
    if (
        resolved != checkout and not resolved.startswith(checkout + os.sep)
        and resolved != working and not resolved.startswith(working + os.sep)
        and resolved != temporary and not resolved.startswith(temporary + os.sep)
        and resolved != runner and not resolved.startswith(runner + os.sep)
    ):
        allowed = ", ".join(dict.fromkeys((checkout, working, temporary, runner)))
        sys.exit(refusal(f"{path!r} is outside the directories it may use: {allowed}. "
                         "Run it from the directory that holds the path"))
    return resolved


def optional_path(path):
    """allowed_path of an option that may be left out or empty: else None."""
    return allowed_path(path) if path else None
