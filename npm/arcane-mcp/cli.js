#!/usr/bin/env node
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// cli.js runs the prebuilt arcane-mcp binary for this platform.
//
// The binary ships in a per-platform package (@jmrp.io/arcane-mcp-<os>-<cpu>,
// an optional dependency of this one); npm installs only the package whose
// os and cpu match, and no code runs at install time. This launcher finds it
// and runs it:
//   - stdio is inherited untouched (the server speaks MCP over it) and argv is
//     passed on as given;
//   - on POSIX, SIGTERM, SIGINT and SIGHUP are passed on to the server, which
//     then shuts down cleanly (and drains HTTP requests) instead of being
//     orphaned; under npm (npx, an npm script) the launcher also watches its
//     parent, because a signal sent to npx stops at npm's shell and the
//     launcher is only reparented, never signalled;
//   - the server's exit code, or the signal that ended it, becomes the
//     launcher's, so clients and supervisors see the real outcome.
// On Windows there are no POSIX signals: Ctrl+C and closing the console
// reach the server directly.
//
// The binaries are static (CGO off), so the Linux packages run on glibc and
// musl (Alpine) alike.
"use strict";

const { spawn } = require("node:child_process");
const { writeSync } = require("node:fs");
const os = require("node:os");

const NAME = "arcane-mcp";
const SCOPE = "@jmrp.io";
const SUPPORTED = new Set(["linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64", "win32-x64", "win32-arm64"]);
const PARENT_POLL_MS = 1000;

// find returns the path of the binary for a platform, or throws what to tell
// the user. resolve is require.resolve: it walks the node_modules this
// launcher was loaded from, so it finds the package in a flat, nested or
// hoisted install and under npx.
function find({ platform, arch }, resolve) {
  const key = `${platform}-${arch}`;
  if (!SUPPORTED.has(key)) {
    throw new Error(
      `unsupported platform ${platform}/${arch}. ` +
        "Prebuilt binaries exist for Linux, macOS and Windows on x64 and arm64; " +
        "elsewhere use the container image (ghcr.io/jmrplens/arcane-mcp) or build from source " +
        "(https://github.com/jmrplens/arcane-mcp).",
    );
  }
  const pkg = `${SCOPE}/${NAME}-${key}`;
  const exe = platform === "win32" ? `${NAME}.exe` : NAME;
  try {
    return resolve(`${pkg}/${exe}`);
  } catch {
    // The usual cause is an install that skipped optional dependencies
    // (--omit=optional, or a lockfile written on another system).
    throw new Error(
      `the ${pkg} package is not installed. It is the optional dependency that carries ` +
        "the binary for this platform: install again without --omit=optional (or delete " +
        "node_modules and the lockfile and reinstall).",
    );
  }
}

// launch runs the server for proc, which is this process: its tests give
// another one, and stand-ins for the functions it calls.
function launch(proc, { resolve = require.resolve, start = spawn, write = writeSync } = {}) {
  const fail = (message) => {
    write(2, `${NAME}: ${message}\n`);
    proc.exit(1);
  };

  let binary;
  try {
    binary = find(proc, resolve);
  } catch (err) {
    fail(err.message);
    return;
  }

  // Handlers first, so a signal that arrives while the server starts is passed
  // on; Node runs them on a later turn of the event loop, when `child` is set.
  const forwarded = proc.platform === "win32" ? [] : ["SIGTERM", "SIGINT", "SIGHUP"];
  let child = null;
  for (const signal of forwarded) proc.on(signal, () => child.kill(signal));

  child = start(binary, proc.argv.slice(2), { stdio: "inherit" });

  if (forwarded.length > 0 && proc.env.npm_lifecycle_event) {
    const parent = proc.ppid;
    const watch = setInterval(() => {
      if (proc.ppid === parent) return;
      clearInterval(watch);
      child.kill("SIGTERM");
    }, PARENT_POLL_MS);
  }

  child.on("error", (err) => {
    // The binary could not be started (or, rarely, a signal not delivered: a
    // running server still ends with "exit" below). Written to the descriptor
    // directly, so the stderr pipe the server shares stays as it is.
    if (child.pid === undefined) fail(`could not start ${binary}: ${err.message}`);
    else write(2, `${NAME}: ${err.message}\n`);
  });

  // Node gives one of the two, never none.
  child.on("exit", (code, signal) => {
    if (signal) {
      // Die of the same signal (its handler removed first, so the launcher does
      // not catch its own), or, if that does not end it, exit 128 + signal.
      proc.removeAllListeners(signal);
      proc.kill(proc.pid, signal);
      proc.exit(128 + os.constants.signals[signal]);
    } else proc.exit(code);
  });
}

module.exports = { launch };

// As the package's command: npm's link or shim runs this file itself.
if (require.main === module) launch(process);
