// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// validate-npm.mjs checks the npm distribution build-npm.mjs assembled,
// offline, before anything reaches the registry (a published npm version is
// permanent).
//
//   node scripts/validate-npm.mjs <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke]
//
// Checks:
//   - the seven packages, in publish order (six platforms, then the
//     launcher), carry one version (and --version's, when given), the
//     BSD-3-Clause license, this repository's URL, its issues page, the
//     funding links and exactly the files they declare;
//   - each platform package confines itself to one os and one cpu and carries
//     its binary, executable, with the SHA-256 build-npm recorded (and the
//     release asset's in --binaries, when given);
//   - the launcher has the `arcane-mcp` bin, mcpName io.github.jmrplens/arcane-mcp
//     (what the MCP Registry checks), the six optional dependencies pinned to
//     its own version, and the README's mcp-name line;
//   - `npm pack` twice gives byte-identical tarballs whose file lists are the
//     declared ones; the tarballs are kept in <out-dir>/tarballs;
//   - --smoke installs the seven tarballs into a temporary prefix (offline,
//     --force so the other platforms' packages install too) and runs the
//     launcher there: `npx --offline --no-install arcane-mcp --version` (never
//     the unscoped npm name, another project's), then an MCP initialize and
//     tools/list over stdio with a dummy Arcane URL and key.
// Exit 1 with every problem listed.

import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, delimiter, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { BOOTSTRAP_VERSION, BUGS, FUNDING, PLATFORMS } from "./build-npm.mjs";

const SCOPE = "@jmrp.io";
const NAME = "arcane-mcp";
const REPO_URL = "git+https://github.com/jmrplens/arcane-mcp.git";
const MCP_NAME = "io.github.jmrplens/arcane-mcp";

// npmTool runs npm or npx. On Windows both are .cmd scripts, which Node
// starts only through a shell (since the fix for CVE-2024-27980), so there
// Node runs the program the script itself starts, in the npm installed beside
// it: no shell reads the arguments. It returns what the tool prints; what it
// says on stderr is only in the error.
export function npmTool(tool, args, options, platform = process.platform) {
  const piped = { encoding: "utf8", stdio: "pipe", ...options };
  if (platform !== "win32") return execFileSync(tool, args, piped);
  const path = (piped.env ?? process.env).PATH ?? "";
  const home = path.split(delimiter).find((dir) => dir !== "" && existsSync(join(dir, `${tool}.cmd`)));
  if (home === undefined) throw new Error(`${tool}.cmd is not on PATH`);
  return execFileSync(process.execPath, [join(home, "node_modules", "npm", "bin", `${tool}-cli.js`), ...args], piped);
}

const sha256 = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");
const readJSON = (path) => JSON.parse(String(readFileSync(path)));
// A sorted copy, without toSorted: `make npm` takes Node 18, which lacks it.
const inOrder = (names) => JSON.stringify([...names].sort((a, b) => a.localeCompare(b)));
/** Whether a, which a package may lack, is a list of the names in b. */
const same = (a, b) => Array.isArray(a) && inOrder(a) === inOrder(b);

function parseArgs(argv) {
  /** @type {{ out?: string, version?: string, binaries?: string, smoke?: boolean }} */
  const args = {};
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--version") args.version = argv[++i];
    else if (arg === "--binaries") args.binaries = argv[++i];
    else if (arg === "--smoke") args.smoke = true;
    else if (!args.out && !arg.startsWith("--")) args.out = resolve(arg);
    else throw new Error(`unknown argument: ${arg}`);
  }
  if (!args.out) throw new Error("usage: validate-npm.mjs <out-dir> [--version <x.y.z>] [--binaries <dir>] [--smoke]");
  return args;
}

// The checks yield each problem they find.

function* checkCommon(pkg, dir, version) {
  if (pkg.version !== version) yield `${pkg.name}: version ${pkg.version}, expected ${version}`;
  if (pkg.license !== "BSD-3-Clause") yield `${pkg.name}: license ${pkg.license}`;
  if (pkg.repository?.url !== REPO_URL) yield `${pkg.name}: repository.url ${pkg.repository?.url} (trusted publishing needs ${REPO_URL})`;
  if (pkg.bugs !== BUGS) yield `${pkg.name}: bugs ${JSON.stringify(pkg.bugs)}, expected ${BUGS}`;
  if (JSON.stringify(pkg.funding) !== JSON.stringify(FUNDING)) yield `${pkg.name}: funding ${JSON.stringify(pkg.funding)}, expected ${JSON.stringify(FUNDING)}`;
  for (const file of pkg.files ?? []) {
    if (!existsSync(join(dir, file))) yield `${pkg.name}: declares ${file}, which is missing`;
  }
}

function* checkPlatform(entry, p, dir, { version, bootstrap, binaries }) {
  const pkg = readJSON(join(dir, "package.json"));
  const want = `${SCOPE}/${NAME}-${p.key}`;
  if (pkg.name !== want || entry.name !== want) yield `package ${p.key} is named ${pkg.name}, expected ${want}`;
  yield* checkCommon(pkg, dir, version);
  if (!same(pkg.os, [p.os]) || !same(pkg.cpu, [p.cpu])) yield `${want}: os ${pkg.os} cpu ${pkg.cpu}, expected ${p.os}/${p.cpu}`;
  if (pkg.bin || pkg.scripts || pkg.dependencies) yield `${want}: a platform package carries no bin, scripts or dependencies`;
  if (bootstrap) return;
  const exe = p.exe ? `${NAME}.exe` : NAME;
  if (!same(pkg.files, [exe, "LICENSE", "THIRD_PARTY_NOTICES"])) yield `${want}: files ${pkg.files}`;
  yield* checkBinary(`${want}: ${exe}`, entry, join(dir, exe), binaries && join(binaries, p.asset));
}

// checkBinary checks a package's binary against the digest build-npm.mjs
// recorded and, when it is given, the release asset.
function* checkBinary(what, entry, binary, asset) {
  if (!existsSync(binary)) {
    yield `${what} missing`;
    return;
  }
  if ((statSync(binary).mode & 0o111) === 0) yield `${what} is not executable`;
  const digest = sha256(binary);
  if (digest !== entry.sha256) yield `${what} is sha256 ${digest}, build-npm recorded ${entry.sha256}`;
  if (asset && digest !== sha256(asset)) yield `${what} is not the release asset ${basename(asset)}`;
}

function* checkLauncher(dir, version, bootstrap) {
  const pkg = readJSON(join(dir, "package.json"));
  if (pkg.name !== `${SCOPE}/${NAME}`) yield `launcher is named ${pkg.name}`;
  yield* checkCommon(pkg, dir, version);
  if (bootstrap) return;
  if (pkg.mcpName !== MCP_NAME) yield `launcher: mcpName ${pkg.mcpName}, expected ${MCP_NAME}`;
  if (JSON.stringify(pkg.bin) !== JSON.stringify({ [NAME]: "cli.js" })) yield `launcher: bin ${JSON.stringify(pkg.bin)}`;
  if (!same(pkg.files, ["cli.js", "README.md", "LICENSE", "THIRD_PARTY_NOTICES"])) yield `launcher: files ${pkg.files}`;
  const want = Object.fromEntries(PLATFORMS.map((p) => [`${SCOPE}/${NAME}-${p.key}`, version]));
  if (JSON.stringify(pkg.optionalDependencies) !== JSON.stringify(want)) {
    yield `launcher: optionalDependencies ${JSON.stringify(pkg.optionalDependencies)}, expected the six at ${version}`;
  }
  if (pkg.dependencies || pkg.scripts) yield "launcher: no dependencies or scripts (nothing runs at install time)";
  if (!String(readFileSync(join(dir, "README.md"))).includes(`mcp-name: ${MCP_NAME}`)) yield "launcher: README lacks the mcp-name line";
  if ((statSync(join(dir, "cli.js")).mode & 0o111) === 0) yield "launcher: cli.js is not executable";
}

// checkPackages checks everything but the tarballs: what manifest.json lists
// in out, against the version and the release's binaries when they are given.
export function* checkPackages(out, { version: expected, binaries } = {}) {
  const { version, bootstrap, packages } = readJSON(join(out, "manifest.json"));
  if (expected && expected !== version) yield `the packages are ${version}, expected ${expected}`;
  if (bootstrap !== (version === BOOTSTRAP_VERSION)) yield `manifest: bootstrap ${bootstrap} with version ${version}`;
  const order = [...PLATFORMS.map((p) => `${SCOPE}/${NAME}-${p.key}`), `${SCOPE}/${NAME}`];
  const names = packages.map((e) => e.name);
  if (JSON.stringify(names) !== JSON.stringify(order)) yield `publish order ${names}`;
  for (const [i, p] of PLATFORMS.entries()) {
    yield* checkPlatform(packages[i], p, join(out, packages[i].dir), { version, bootstrap, binaries });
  }
  yield* checkLauncher(join(out, packages.at(-1).dir), version, bootstrap);
}

// reportOf returns npm's report of the one package it packed: npm 11 prints
// an array of reports, npm 12 an object keyed by package name.
export function reportOf(printed) {
  const reports = JSON.parse(printed);
  return Array.isArray(reports) ? reports[0] : Object.values(reports)[0];
}

// pack packs dir into dest and returns npm's report of the tarball.
function pack(dir, dest) {
  mkdirSync(dest, { recursive: true });
  return reportOf(npmTool("npm", ["pack", dir, "--json", "--pack-destination", dest, "--ignore-scripts"]));
}

// checkTarballs packs every package of out twice, keeps the first pack in
// out/tarballs, and returns the tarballs in publish order.
export function checkTarballs(out, packer = pack) {
  const first = join(out, "tarballs");
  const second = mkdtempSync(join(tmpdir(), "arcane-mcp-npm-"));
  rmSync(first, { recursive: true, force: true });
  const problems = [];
  const tarballs = [];
  try {
    for (const entry of readJSON(join(out, "manifest.json")).packages) {
      const dir = join(out, entry.dir);
      const report = packer(dir, first);
      packer(dir, second);
      const declared = readJSON(join(dir, "package.json")).files;
      const packed = report.files.map((f) => f.path);
      if (!same(packed, [...new Set([...declared, "package.json", "README.md"])])) {
        problems.push(`${entry.name}: the tarball holds ${packed}, not the declared files`);
      }
      if (sha256(join(first, report.filename)) !== sha256(join(second, report.filename))) {
        problems.push(`${entry.name}: two packs of the same directory differ`);
      }
      tarballs.push(join(first, report.filename));
      process.stdout.write(`  ${report.filename}  ${report.size} bytes, ${report.entryCount} files\n`);
    }
  } finally {
    rmSync(second, { recursive: true });
  }
  return { tarballs, problems };
}

// smoke installs every tarball offline and runs the launcher from the prefix.
export async function smoke(tarballs, version) {
  const problems = [];
  const prefix = mkdtempSync(join(tmpdir(), "arcane-mcp-npm-smoke-"));
  try {
    npmTool("npm", ["init", "-y"], { cwd: prefix });
    npmTool("npm", ["install", "--offline", "--force", "--no-audit", "--no-fund", "--ignore-scripts", ...tarballs], { cwd: prefix });
    const printed = npmTool("npx", ["--offline", "--no-install", NAME, "--version"], { cwd: prefix }).trim();
    if (printed.startsWith(`${NAME} ${version} (`)) process.stdout.write(`  npx ${NAME} --version: ${printed}\n`);
    else problems.push(`npx ${NAME} --version printed "${printed}"`);
    const answers = await initialize(join(prefix, "node_modules", ".bin", NAME));
    const info = answers.get(1)?.result?.serverInfo;
    if (info?.name !== NAME || info.version !== version) problems.push(`initialize through the launcher answered ${JSON.stringify(info)}`);
    const tools = answers.get(2)?.result?.tools?.map((t) => t.name);
    if (!same(tools, ["arcane_execute_action", "arcane_find_action"])) problems.push(`tools/list through the launcher answered ${tools}`);
    if (!problems.length) process.stdout.write(`  initialize and tools/list through the launcher: ${info.name} ${info.version}, ${tools.length} tools\n`);
  } finally {
    rmSync(prefix, { recursive: true });
  }
  return problems;
}

// initialize runs bin over stdio and returns its answers by id, closing its
// input once both have arrived (the server ends the session at end of input).
export function initialize(bin, timeoutMs = 20000) {
  return new Promise((done, fail) => {
    const child = spawn(bin, [], {
      env: { ...process.env, ARCANE_URL: "https://arcane.invalid:3552", ARCANE_API_KEY: "npm-smoke-test" },
      stdio: ["pipe", "pipe", "ignore"],
    });
    const answers = new Map();
    let buffer = "";
    const timer = setTimeout(() => {
      child.kill("SIGTERM");
      fail(new Error(`no answer to initialize and tools/list within ${timeoutMs / 1000}s`));
    }, timeoutMs);
    child.stdout.on("data", (chunk) => {
      buffer += chunk;
      const lines = buffer.split("\n");
      buffer = lines.pop();
      for (const line of lines) {
        try {
          const msg = JSON.parse(line);
          if (msg.id !== undefined) answers.set(msg.id, msg);
        } catch {
          // not JSON-RPC; ignore
        }
      }
      if (answers.has(1) && answers.has(2)) child.stdin.end();
    });
    // Not "exit": its last output may still be on the way then.
    child.on("close", () => {
      clearTimeout(timer);
      done(answers);
    });
    const send = (msg) => child.stdin.write(`${JSON.stringify(msg)}\n`);
    send({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "validate-npm", version: "0" } } });
    send({ jsonrpc: "2.0", method: "notifications/initialized" });
    send({ jsonrpc: "2.0", id: 2, method: "tools/list" });
  });
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const { version, bootstrap } = readJSON(join(args.out, "manifest.json"));
  const problems = [...checkPackages(args.out, args)];
  process.stdout.write(`npm packages ${version}:\n`);
  const packed = checkTarballs(args.out);
  problems.push(...packed.problems);
  if (args.smoke && !bootstrap && !problems.length) problems.push(...(await smoke(packed.tarballs, version)));
  if (problems.length) throw new Error(problems.join("\nvalidate-npm: "));
  process.stdout.write("validate-npm: ok\n");
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    await main();
  } catch (err) {
    process.stderr.write(`validate-npm: ${err.message}\n`);
    process.exit(1);
  }
}
