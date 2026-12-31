// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { EventEmitter } from "node:events";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import launcher from "./cli.js";

const cli = fileURLToPath(new URL("cli.js", import.meta.url));

/** A process and a server, and what the launcher does to them. */
function run({ platform = "linux", arch = "x64", env = {}, resolve = (name) => `/m/${name}` } = {}) {
  const server = Object.assign(new EventEmitter(), { pid: 42, signals: [] });
  server.kill = (signal) => server.signals.push(signal);
  const written = [];
  const proc = Object.assign(new EventEmitter(), {
    platform,
    arch,
    env,
    pid: 7,
    ppid: 1000,
    argv: ["node", "cli.js", "--http", ":8080"],
    ended: [],
    kill: (id, signal) => proc.ended.push([id, signal, proc.listenerCount(signal)]),
    exit: (code) => proc.ended.push(code),
  });
  const started = [];
  launcher.launch(proc, {
    resolve,
    start: (...args) => {
      started.push(args);
      return server;
    },
    write: (fd, text) => written.push([fd, text]),
  });
  return { proc, server, started, written };
}

test("the binary of the platform runs with the arguments and the streams as given", () => {
  const { started } = run();
  assert.deepEqual(started, [["/m/@jmrp.io/arcane-mcp-linux-x64/arcane-mcp", ["--http", ":8080"], { stdio: "inherit" }]]);
  for (const arch of ["x64", "arm64"]) {
    for (const [platform, exe] of [["linux", ""], ["darwin", ""], ["win32", ".exe"]]) {
      assert.equal(run({ platform, arch }).started[0][0], `/m/@jmrp.io/arcane-mcp-${platform}-${arch}/arcane-mcp${exe}`);
    }
  }
});

test("a platform without a binary is refused, with what to use instead", () => {
  const { proc, started, written } = run({ platform: "freebsd" });
  assert.deepEqual([proc.ended, started], [[1], []]);
  const told =
    "arcane-mcp: unsupported platform freebsd/x64. Prebuilt binaries exist for Linux, macOS and Windows on x64 and arm64; " +
    "elsewhere use the container image (ghcr.io/jmrplens/arcane-mcp) or build from source (https://github.com/jmrplens/arcane-mcp).\n";
  assert.deepEqual(written, [[2, told]]);
});

test("an install without the platform's package says how to repair it", () => {
  const resolve = () => {
    throw new Error("not found");
  };
  const { proc, started, written } = run({ resolve });
  assert.deepEqual([proc.ended, started], [[1], []]);
  const told =
    "arcane-mcp: the @jmrp.io/arcane-mcp-linux-x64 package is not installed. It is the optional dependency that carries the binary " +
    "for this platform: install again without --omit=optional (or delete node_modules and the lockfile and reinstall).\n";
  assert.deepEqual(written, [[2, told]]);
});

test("signals go on to the server, except on Windows", () => {
  const { proc, server } = run();
  for (const signal of ["SIGTERM", "SIGINT", "SIGHUP"]) proc.emit(signal);
  assert.deepEqual(server.signals, ["SIGTERM", "SIGINT", "SIGHUP"]);
  assert.deepEqual(run({ platform: "win32" }).proc.eventNames(), []);
});

test("under npm the server ends with the launcher's parent", (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  const { proc, server } = run({ env: { npm_lifecycle_event: "npx" } });
  t.mock.timers.tick(3000);
  assert.deepEqual(server.signals, []);
  proc.ppid = 1;
  t.mock.timers.tick(3000);
  assert.deepEqual(server.signals, ["SIGTERM"]);

  for (const other of [{}, { platform: "win32", env: { npm_lifecycle_event: "npx" } }]) {
    const alone = run(other);
    alone.proc.ppid = 1;
    t.mock.timers.tick(3000);
    assert.deepEqual(alone.server.signals, []);
  }
});

test("a server that does not start is an error, a signal it did not get is not", () => {
  const missing = run();
  missing.server.pid = undefined;
  missing.server.emit("error", new Error("EACCES"));
  assert.deepEqual(missing.proc.ended, [1]);
  assert.match(missing.written[0][1], /^arcane-mcp: could not start \/m\/\S+: EACCES\n$/);
  const running = run();
  running.server.emit("error", new Error("EPERM"));
  assert.deepEqual([running.proc.ended, running.written], [[], [[2, "arcane-mcp: EPERM\n"]]]);
});

test("the launcher ends as the server ended", () => {
  const { proc, server } = run();
  server.emit("exit", 3, null);
  assert.deepEqual(proc.ended, [3]);
  const killed = run();
  killed.server.emit("exit", null, "SIGTERM");
  assert.deepEqual(killed.proc.ended, [[7, "SIGTERM", 0], 143]);
});

/** A directory for NODE_PATH with this platform's package, whose binary is a shell script. */
function installed(t, script) {
  const root = mkdtempSync(join(tmpdir(), "arcane-mcp-cli-"));
  t.after(() => rmSync(root, { recursive: true }));
  const binary = join(root, `@jmrp.io/arcane-mcp-${process.platform}-${process.arch}/arcane-mcp`);
  mkdirSync(dirname(binary), { recursive: true });
  writeFileSync(binary, `#!/bin/sh\n${script}\n`, { mode: 0o755 });
  return { ...process.env, NODE_PATH: root };
}

// The stand-in for the binary is a shell script.
const posix = { skip: process.platform === "win32" };

test("the command passes on its input, its arguments and the exit code", posix, (t) => {
  const env = installed(t, 'cat; echo "$@"; exit 5');
  const { status, stdout, stderr } = spawnSync(process.execPath, [cli, "--version", "a b"], { env, input: "in\n", encoding: "utf8" });
  assert.deepEqual([status, stdout, stderr], [5, "in\n--version a b\n", ""]);
});

test("the command passes on a signal and dies of the server's", posix, async (t) => {
  const child = spawn(process.execPath, [cli], {
    // It ends by itself after some ten seconds: a launcher that passes no signal on leaves nothing behind.
    env: installed(t, "trap 'echo stopping; trap - TERM; kill -TERM $$' TERM\necho ready\nfor i in $(seq 100); do sleep 0.1; done"),
    stdio: ["ignore", "pipe", "inherit"],
  });
  let printed = "";
  child.stdout.on("data", (chunk) => {
    printed += chunk;
    if (printed === "ready\n") child.kill("SIGTERM");
  });
  const ended = await new Promise((done) => child.on("close", (...args) => done(args)));
  assert.deepEqual([ended, printed], [[null, "SIGTERM"], "ready\nstopping\n"]);
});
