// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// The two scripts that make and check the npm packages, on stand-in binaries.
// The release runs them on the real ones (make check-npm, publish-npm.yml).
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  chmodSync,
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import { setTimeout } from "node:timers/promises";
import { fileURLToPath } from "node:url";

import { PLATFORMS } from "./build-npm.mjs";
import { checkPackages, checkTarballs, initialize, npmTool, reportOf, smoke } from "./validate-npm.mjs";

const VERSION = "1.2.3";
const COMMAND = "arcane-mcp";
// How the smoke run names its first call: the command the package installs,
// not a package to fetch.
const LAUNCHED = `npx ${COMMAND} --version`;
const temporary = mkdtempSync(join(tmpdir(), "arcane-mcp-npm-test-"));
after(() => rmSync(temporary, { recursive: true }));

let made = 0;
/** A path in the temporary directory that nothing else uses. */
const fresh = () => join(temporary, String((made += 1)));

// What the server answers in the least of a session: the version, then
// initialize and tools/list, with a line that is no JSON and one that answers
// nothing. SAYS makes it another program, and INITIALIZES a server of another
// version than the one it prints.
const binary = `#!/usr/bin/env node
const says = process.env.SAYS ?? "arcane-mcp";
const version = process.env.INITIALIZES ?? "${VERSION}";
if (process.argv[2] === "--version") console.log(says + " ${VERSION} (stand-in)");
else {
	console.log("starting");
	console.log(JSON.stringify({ jsonrpc: "2.0", method: "notifications/message" }));
	let left = "";
	process.stdin.on("data", (chunk) => {
		const lines = (left + chunk).split("\\n");
		left = lines.pop();
		for (const { id } of lines.map(JSON.parse)) {
			if (id === 1) console.log(JSON.stringify({ id, result: { serverInfo: { name: says, version } } }));
			const tools = [{ name: "arcane_find_action" }, { name: "arcane_execute_action" }];
			if (id === 2) console.log(JSON.stringify({ id, result: says === "arcane-mcp" ? { tools } : {} }));
		}
	});
}
`;

/** The assets of a release: the six binaries, the notices and their digests. */
function release() {
  const dir = fresh();
  mkdirSync(dir);
  let sums = "a line that is no digest\n";
  for (const name of ["THIRD_PARTY_NOTICES", ...PLATFORMS.map(({ asset }) => asset)]) {
    const text = name === "THIRD_PARTY_NOTICES" ? "notices" : `${binary}// ${name}\n`;
    writeFileSync(join(dir, name), text);
    // As sha256sum writes a file read as text, and as binary.
    const [mark, end] = name.endsWith(".exe") ? ["*", "\r\n"] : [" ", "\n"];
    sums += `${createHash("sha256").update(text).digest("hex")} ${mark}${name}${end}`;
  }
  // The last one of a name counts, and this one is no line of sha256sum's.
  sums += `# ${"0".repeat(64)}  THIRD_PARTY_NOTICES\n`;
  writeFileSync(join(dir, "checksums.txt"), sums);
  return dir;
}

// For npm, whether a script or a test here runs it.
Object.assign(process.env, { npm_config_cache: join(temporary, "cache"), npm_config_update_notifier: "false" });

/** Runs one of the scripts as the release does. */
const run = (script, args) =>
  spawnSync(process.execPath, [fileURLToPath(new URL(script, import.meta.url)), ...args], { encoding: "utf8" });

/** A release whose binary for Linux on arm64 is not the one of the others. */
function stale() {
  const dir = release();
  writeFileSync(join(dir, "arcane-mcp-linux-arm64"), "another build");
  return dir;
}

/** The packages build-npm.mjs makes of these arguments. */
function build(...args) {
  const out = fresh();
  const { status, stderr } = run("build-npm.mjs", [...args, "--out", out]);
  assert.deepEqual([status, stderr], [0, ""]);
  return out;
}

const read = (...path) => JSON.parse(readFileSync(join(...path), "utf8"));

// The packages need the execute bit, which Windows neither has nor reports.
const posix = { skip: process.platform === "win32" };
const assets = process.platform === "win32" ? "" : release();
const packages = assets && build("--binaries", assets, "--version", VERSION);

test("build-npm.mjs refuses what it cannot build from", posix, () => {
  const refusal = (...args) => {
    const { status, stdout, stderr } = run("build-npm.mjs", [...args, "--out", fresh()]);
    assert.deepEqual([status, stdout], [1, ""]);
    return stderr;
  };
  const given = (dir) => refusal("--binaries", dir, "--version", VERSION);
  assert.equal(refusal("--other"), "build-npm: unknown argument: --other\n");
  assert.equal(refusal(), "build-npm: --binaries <dir> is required\n");
  assert.equal(refusal("--binaries", assets), "build-npm: --version must be X.Y.Z, got null\n");
  for (const version of ["1.2", "v1.2.3", "1.2.3-rc.1"]) {
    assert.equal(refusal("--binaries", assets, "--version", version), `build-npm: --version must be X.Y.Z, got ${version}\n`);
  }
  assert.match(refusal("--binaries", fresh(), "--version", "10.20.30"), /checksums\.txt not found/);

  const dir = release();
  writeFileSync(join(dir, "arcane-mcp-linux-arm64"), "swapped");
  assert.match(given(dir), /^build-npm: arcane-mcp-linux-arm64 is sha256 [0-9a-f]{64}, checksums\.txt says [0-9a-f]{64}\n$/);
  writeFileSync(join(dir, "checksums.txt"), "");
  assert.match(given(dir), /THIRD_PARTY_NOTICES is not listed in \S+checksums\.txt/);
  rmSync(join(dir, "checksums.txt"));
  assert.match(given(dir), /checksums\.txt not found: refusing unverified binaries \(--allow-unverified\)/);
  rmSync(join(dir, "arcane-mcp-linux-arm64"));
  assert.match(refusal("--binaries", dir, "--version", VERSION, "--allow-unverified"), /arcane-mcp-linux-arm64 not found/);
});

test("the packages of a release are these, and so are the placeholders", posix, () => {
  const committed = read(fileURLToPath(new URL("../npm/arcane-mcp/package.template.json", import.meta.url)));
  const digest = (name) => createHash("sha256").update(readFileSync(join(assets, name))).digest("hex");
  const mode = (...path) => statSync(join(...path)).mode & 0o777;
  const shared = {
    homepage: "https://docs.jmrp.io/arcane-mcp/",
    bugs: "https://github.com/jmrplens/arcane-mcp/issues",
    repository: { type: "git", url: "git+https://github.com/jmrplens/arcane-mcp.git" },
    license: "BSD-3-Clause",
    funding: committed.funding,
    author: "José M. Requena Plens",
  };
  const platforms = [
    ["linux", "x64", "arcane-mcp-linux-amd64", "arcane-mcp"],
    ["linux", "arm64", "arcane-mcp-linux-arm64", "arcane-mcp"],
    ["darwin", "x64", "arcane-mcp-darwin-amd64", "arcane-mcp"],
    ["darwin", "arm64", "arcane-mcp-darwin-arm64", "arcane-mcp"],
    ["win32", "x64", "arcane-mcp-windows-amd64.exe", "arcane-mcp.exe"],
    ["win32", "arm64", "arcane-mcp-windows-arm64.exe", "arcane-mcp.exe"],
  ];
  const launcher = { name: "@jmrp.io/arcane-mcp", dir: "arcane-mcp", binary: null, sha256: null };
  const placeholders = build("--bootstrap");
  for (const [os, cpu, asset, exe] of platforms) {
    const key = `${os}-${cpu}`;
    const name = `@jmrp.io/arcane-mcp-${key}`;
    const its = { ...shared, name, os: [os], cpu: [cpu], preferUnplugged: true };
    assert.deepEqual(read(packages, key, "package.json"), {
      ...its,
      version: VERSION,
      description: `The arcane-mcp binary for ${os} ${cpu}, installed as an optional dependency of @jmrp.io/arcane-mcp.`,
      files: [exe, "LICENSE", "THIRD_PARTY_NOTICES"],
    });
    assert.equal(
      readFileSync(join(packages, key, "README.md"), "utf8"),
      `# ${name}\n\nThe ${os}/${cpu} binary of [@jmrp.io/arcane-mcp](https://www.npmjs.com/package/@jmrp.io/arcane-mcp). ` +
        `Install that package (or run \`npx -y @jmrp.io/arcane-mcp\`); npm adds this one on ${os}/${cpu}.\n`,
    );
    assert.ok(readFileSync(join(packages, key, exe)).equals(readFileSync(join(assets, asset))));
    assert.deepEqual([mode(packages, key, exe), mode(packages, key, "THIRD_PARTY_NOTICES")], [0o755, 0o644]);

    assert.deepEqual(read(placeholders, key, "package.json"), {
      ...its,
      version: "0.0.0-bootstrap.0",
      description: "Placeholder that reserves the name; install @jmrp.io/arcane-mcp instead.",
      files: ["LICENSE"],
    });
    assert.equal(
      readFileSync(join(placeholders, key, "README.md"), "utf8"),
      `# ${name}\n\nA placeholder that reserves the name. Install @jmrp.io/arcane-mcp instead.\n`,
    );
    assert.deepEqual(readdirSync(join(placeholders, key)).length, 3);
  }

  const names = platforms.map(([os, cpu]) => `@jmrp.io/arcane-mcp-${os}-${cpu}`);
  assert.deepEqual(read(packages, "arcane-mcp", "package.json"), {
    ...committed,
    version: VERSION,
    optionalDependencies: Object.fromEntries(names.map((name) => [name, VERSION])),
  });
  // The template travels under its real name only, its fields in their order.
  assert.deepEqual(Object.keys(read(packages, "arcane-mcp", "package.json")), Object.keys(committed));
  assert.deepEqual(
    new Set(readdirSync(join(packages, "arcane-mcp"))),
    new Set(["LICENSE", "README.md", "THIRD_PARTY_NOTICES", "cli.js", "package.json"]),
  );
  assert.deepEqual(
    ["cli.js", "README.md", "LICENSE", "THIRD_PARTY_NOTICES"].map((name) => mode(packages, "arcane-mcp", name)),
    [0o755, 0o644, 0o644, 0o644],
  );
  assert.deepEqual(read(placeholders, "arcane-mcp", "package.json"), {
    ...shared,
    name: "@jmrp.io/arcane-mcp",
    version: "0.0.0-bootstrap.0",
    description: `Placeholder that reserves the name; the first release replaces it. ${committed.description}`,
    repository: { ...shared.repository, directory: "npm/arcane-mcp" },
    files: ["LICENSE"],
  });
  assert.equal(
    readFileSync(join(placeholders, "arcane-mcp", "README.md"), "utf8"),
    "# @jmrp.io/arcane-mcp\n\nA placeholder that reserves the name. See https://docs.jmrp.io/arcane-mcp/\n",
  );

  const listed = (binaryOf) => [...platforms.map(([os, cpu, asset, exe], i) => ({ name: names[i], dir: `${os}-${cpu}`, ...binaryOf(asset, exe) })), launcher];
  assert.deepEqual(read(packages, "manifest.json"), {
    version: VERSION,
    bootstrap: false,
    verified: true,
    packages: listed((asset, exe) => ({ binary: exe, sha256: digest(asset) })),
  });
  assert.deepEqual(read(placeholders, "manifest.json"), {
    version: "0.0.0-bootstrap.0",
    bootstrap: true,
    verified: false,
    packages: listed(() => ({ binary: null, sha256: null })),
  });
});

test("build-npm.mjs names what it made, in a directory that keeps nothing of before", posix, () => {
  const out = fresh();
  for (const name of ["linux-x64", "arcane-mcp"]) {
    mkdirSync(join(out, name), { recursive: true });
    writeFileSync(join(out, name, "old"), "");
  }
  const { stdout } = run("build-npm.mjs", ["--bootstrap", "--out", out]);
  const names = [...PLATFORMS.map(({ key }) => `-${key}`), ""].map((end) => `  @jmrp.io/arcane-mcp${end}\n`);
  assert.equal(stdout, `npm packages 0.0.0-bootstrap.0 in ${out} (publish order):\n${names.join("")}`);
  for (const name of ["linux-x64", "arcane-mcp"]) assert.ok(!existsSync(join(out, name, "old")));
});

test("without --out the packages go to dist/npm of the repository", posix, () => {
  const root = fresh();
  for (const name of ["LICENSE", "npm/arcane-mcp/package.template.json", "scripts/build-npm.mjs"]) {
    cpSync(fileURLToPath(new URL(`../${name}`, import.meta.url)), join(root, name));
  }
  const { status, stderr } = spawnSync(process.execPath, [join(realpathSync(root), "scripts/build-npm.mjs"), "--bootstrap"], { encoding: "utf8" });
  assert.deepEqual([status, stderr], [0, ""]);
  assert.equal(read(root, "dist/npm/manifest.json").packages.length, 7);
});

test("the manifest says whether the binaries were verified", posix, () => {
  const dir = release();
  rmSync(join(dir, "checksums.txt"));
  assert.equal(read(build("--binaries", dir, "--version", VERSION, "--allow-unverified"), "manifest.json").verified, false);
  assert.equal(read(packages, "manifest.json").verified, true);
});

test("the packages it makes are accepted, installed and run", posix, () => {
  const { status, stdout, stderr } = run("validate-npm.mjs", [packages, "--version", VERSION, "--binaries", assets, "--smoke"]);
  assert.deepEqual([status, stderr], [0, ""]);
  assert.ok(stdout.includes(`${LAUNCHED}: arcane-mcp 1.2.3 (stand-in)\n`), stdout);
  assert.match(stdout, /\(stand-in\)\n.*: arcane-mcp 1\.2\.3, 2 tools\nvalidate-npm: ok\n$/);
  // Nothing is installed without --smoke.
  assert.match(run("validate-npm.mjs", [packages]).stdout, /files\nvalidate-npm: ok\n$/);
});

test("packages with a problem are refused without running them", posix, () => {
  const { status, stdout, stderr } = run("validate-npm.mjs", [packages, "--version", "2.0.0", "--binaries", stale(), "--smoke"]);
  assert.equal(status, 1);
  assert.deepEqual(stderr.split("\n"), [
    "validate-npm: the packages are 1.2.3, expected 2.0.0",
    "validate-npm: @jmrp.io/arcane-mcp-linux-arm64: arcane-mcp is not the release asset arcane-mcp-linux-arm64",
    "",
  ]);
  assert.match(stdout, /^npm packages 1\.2\.3:\n(?: {2}jmrp\.io-arcane-mcp-\S+\.tgz {2}\d+ bytes, \d files\n){7}$/);
});

test("a binary that answers as another program or version is refused", posix, async (t) => {
  t.after(() => {
    delete process.env.SAYS;
    delete process.env.INITIALIZES;
  });
  const tarballs = readdirSync(join(packages, "tarballs")).map((name) => join(packages, "tarballs", name));
  assert.equal(tarballs.length, 7);
  process.env.INITIALIZES = "1.2.4";
  assert.deepEqual(await smoke(tarballs, VERSION), [
    'initialize through the launcher answered {"name":"arcane-mcp","version":"1.2.4"}',
  ]);
  process.env.SAYS = "other";
  process.env.INITIALIZES = VERSION;
  assert.deepEqual(await smoke(tarballs, VERSION), [
    `${LAUNCHED} printed "other 1.2.3 (stand-in)"`,
    'initialize through the launcher answered {"name":"other","version":"1.2.3"}',
    "tools/list through the launcher answered undefined",
  ]);
});

test("no script of a package runs when it is packed or installed", posix, async () => {
  const ran = fresh();
  const out = fresh();
  const [packed, installed] = ["prepack", "postinstall"].map((name) => ({ name, dir: join(out, name) }));
  for (const { name, dir } of [packed, installed]) {
    mkdirSync(dir, { recursive: true });
    const pkg = { name, version: "1.0.0", files: ["package.json"], scripts: { [name]: `echo ${name} >> '${ran}'` } };
    writeFileSync(join(dir, "package.json"), JSON.stringify(pkg));
  }
  writeFileSync(join(out, "manifest.json"), JSON.stringify({ packages: [packed, installed].map(({ name }) => ({ name, dir: name })) }));
  const { tarballs } = checkTarballs(out);
  assert.equal(tarballs.length, 2);
  // Neither has the launcher, so npx finds nothing to run.
  await assert.rejects(smoke(tarballs, "1.0.0"), /Command failed: npx /);
  assert.ok(!existsSync(ran), "a script ran");
});

/** An executable file with this text. */
function executable(text, path = fresh()) {
  writeFileSync(path, text, { mode: 0o755 });
  return path;
}

test("npm and npx get these arguments, in a directory of their own, and say nothing", posix, async (t) => {
  const tools = fresh();
  mkdirSync(tools);
  const [calls, sent] = [fresh(), fresh()];
  // They note how they were called. The server notes what it was sent and
  // answers with what it was given, or with the ANSWERS of a test; npx prints
  // the PRINTED of one.
  const server = executable(`#!/bin/sh
read -r a; read -r b; read -r c
[ $# = 0 ] || exit
printf '%s\\n' "$a" "$b" "$c" > '${sent}'
if [ -n "\${ANSWERS+given}" ]; then printf '%s' "$ANSWERS"; exit; fi
echo '{"id":1,"result":{"serverInfo":{"name":"'"$ARCANE_URL"'","version":"'"$ARCANE_API_KEY"'"}}}'
echo '{"id":2}'
`);
  const tool = `#!/bin/sh
echo noise >&2
echo "$(pwd -P)|$(basename "$0") $*" >> '${calls}'
case "$(basename "$0") $1" in
"npm pack") echo > "$5/p.tgz"; echo '[{"filename":"p.tgz","size":1,"entryCount":1,"files":[]}]' ;;
"npm install") mkdir -p node_modules/.bin; cp '${server}' node_modules/.bin/arcane-mcp ;;
npx*) echo "\${PRINTED:-arcane-mcp ${VERSION} (x)}" ;;
esac
`;
  for (const name of ["npm", "npx"]) executable(tool, join(tools, name));
  const { PATH } = process.env;
  t.after(() => {
    process.env.PATH = PATH;
    delete process.env.ANSWERS;
    delete process.env.PRINTED;
  });
  process.env.PATH = `${tools}:${PATH}`;
  /** What was called since the last time: the directory and the command. */
  const called = () => {
    const lines = readFileSync(calls, "utf8").trim().split("\n");
    rmSync(calls);
    return lines.map((line) => line.split("|"));
  };

  assert.deepEqual(await smoke(["a.tgz", "b.tgz"], VERSION), [
    'initialize through the launcher answered {"name":"https://arcane.invalid:3552","version":"npm-smoke-test"}',
    "tools/list through the launcher answered undefined",
  ]);
  const smoked = called();
  assert.deepEqual(
    smoked.map(([, command]) => command),
    [
      "npm init -y",
      "npm install --offline --force --no-audit --no-fund --ignore-scripts a.tgz b.tgz",
      "npx --offline --no-install arcane-mcp --version",
    ],
  );
  const [prefix, ...others] = new Set(smoked.map(([directory]) => directory));
  assert.deepEqual(others, []);
  assert.ok(prefix.startsWith(join(realpathSync(tmpdir()), "arcane-mcp-npm-smoke-")), prefix);
  assert.ok(!existsSync(prefix));
  assert.deepEqual(readFileSync(sent, "utf8").trim().split("\n").map(JSON.parse), [
    {
      jsonrpc: "2.0",
      id: 1,
      method: "initialize",
      params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "validate-npm", version: "0" } },
    },
    { jsonrpc: "2.0", method: "notifications/initialized" },
    { jsonrpc: "2.0", id: 2, method: "tools/list" },
  ]);

  const none = ["initialize through the launcher answered undefined", "tools/list through the launcher answered undefined"];
  for (const answers of ["", '{"id":1,"error":{}}\n{"id":2,"error":{}}\n', '{"id":1,"result":{}}\n{"id":2,"result":{}}\n']) {
    process.env.ANSWERS = answers;
    assert.deepEqual(await smoke([], VERSION), none, answers);
  }
  const good = (name, version) =>
    `{"id":1,"result":{"serverInfo":{"name":"${name}","version":"${version}"}}}\n` +
    '{"id":2,"result":{"tools":[{"name":"arcane_find_action"},{"name":"arcane_execute_action"}]}}\n';
  process.env.ANSWERS = good("arcane-mcp", VERSION);
  assert.deepEqual(await smoke([], VERSION), []);
  for (const printed of [`arcane-mcp ${VERSION}`, `arcane-mcp ${VERSION}1 (x)`, `an arcane-mcp ${VERSION} (x)`]) {
    process.env.PRINTED = printed;
    assert.deepEqual(await smoke([], VERSION), [`${LAUNCHED} printed "${printed}"`]);
  }
  delete process.env.PRINTED;
  for (const [name, version] of [["arcane-mcp", "1.2.4"], ["other", VERSION]]) {
    process.env.ANSWERS = good(name, version);
    assert.deepEqual(await smoke([], VERSION), [`initialize through the launcher answered {"name":"${name}","version":"${version}"}`]);
  }
  called();

  const { stderr } = run("validate-npm.mjs", [packages]);
  assert.match(stderr, /^validate-npm: @jmrp\.io\/arcane-mcp-linux-x64: the tarball holds /);
  assert.doesNotMatch(stderr, /noise/);
  const [[, first], [, second]] = called();
  const directory = join(packages, "linux-x64");
  assert.equal(first, `npm pack ${directory} --json --pack-destination ${join(packages, "tarballs")} --ignore-scripts`);
  const again = `npm pack ${directory} --json --pack-destination ${join(tmpdir(), "arcane-mcp-npm-")}`;
  assert.ok(second.startsWith(again), second);
  assert.ok(!existsSync(second.split(" ")[5]));
});

test("a server's answers are read however they arrive", posix, async () => {
  const timers = () => process.getActiveResourcesInfo().filter((name) => name === "Timeout").length;
  const before = timers();
  // It logs more than a pipe holds. Once it has read the three messages it
  // ends, and its answers come later.
  const late = executable(`#!/bin/sh\nhead -c 1000000 /dev/zero >&2\nread a; read b; read c\n(sleep 0.3; echo '{"id":1}'; echo '{"id":2}') &\n`);
  assert.deepEqual([...(await initialize(late)).keys()], [1, 2]);
  assert.equal(timers(), before);
  // One in two pieces, after lines that are no answer. Its input has to stay
  // open until then.
  const pieces = executable(`#!/usr/bin/env node
let ended = false;
process.stdin.on("end", () => (ended = true)).resume();
process.stdout.write('{"id":1}\\nstarting\\n{"method":"x"}\\n{"id');
setTimeout(() => process.stdout.write(ended ? '":9}\\n' : '":2}\\n'), 300);
`);
  assert.deepEqual([...(await initialize(pieces)).keys()], [1, 2]);
});

test("importing the scripts runs neither", () => {
  for (const script of ["build-npm.mjs", "validate-npm.mjs"]) {
    const code = `await import(${JSON.stringify(new URL(script, import.meta.url).href)})`;
    const { status, stdout, stderr } = spawnSync(process.execPath, ["--input-type=module", "-e", code], { encoding: "utf8" });
    assert.deepEqual([status, stdout, stderr], [0, "", ""], script);
  }
});

test("the placeholders that reserve the names are accepted, and there is nothing to run", posix, () => {
  const out = build("--bootstrap");
  const { status, stdout, stderr } = run("validate-npm.mjs", [out, "--smoke"]);
  assert.deepEqual([status, stderr], [0, ""]);
  assert.match(stdout, /files\nvalidate-npm: ok\n$/);
  assert.ok(!existsSync(join(out, "arcane-mcp", "cli.js")));
});

test("validate-npm.mjs says how it is used", () => {
  assert.match(run("validate-npm.mjs", []).stderr, /^validate-npm: usage: validate-npm\.mjs <out-dir>/);
  assert.equal(run("validate-npm.mjs", ["out", "more"]).stderr, "validate-npm: unknown argument: more\n");
  assert.equal(run("validate-npm.mjs", ["--other"]).stderr, "validate-npm: unknown argument: --other\n");
});

test("what is wrong with a package is said of that package", posix, () => {
  /** The problems after one change to a package's package.json, or to its files. */
  const problems = (dir, change, options) => {
    const out = fresh();
    cpSync(packages, out, { recursive: true });
    const path = join(out, dir, dir ? "package.json" : "manifest.json");
    const pkg = read(path);
    change(pkg, join(out, dir));
    writeFileSync(path, JSON.stringify(pkg));
    return [...checkPackages(out, options)];
  };
  const none = () => {};
  const linux = (change, options) => problems("linux-x64", change, options);
  const launcher = (change) => problems("arcane-mcp", change);
  const name = "@jmrp.io/arcane-mcp-linux-x64";

  assert.deepEqual(problems("", none), []);
  assert.deepEqual(problems("", none, { version: "2.0.0" }), ["the packages are 1.2.3, expected 2.0.0"]);
  assert.deepEqual(problems("", (manifest) => (manifest.packages[0].name = "x")), [
    "publish order x,@jmrp.io/arcane-mcp-linux-arm64,@jmrp.io/arcane-mcp-darwin-x64,@jmrp.io/arcane-mcp-darwin-arm64," +
      "@jmrp.io/arcane-mcp-win32-x64,@jmrp.io/arcane-mcp-win32-arm64,@jmrp.io/arcane-mcp",
    `package linux-x64 is named ${name}, expected ${name}`,
  ]);
  assert.equal(problems("", (manifest) => (manifest.bootstrap = true))[0], "manifest: bootstrap true with version 1.2.3");

  assert.deepEqual(
    linux((pkg) => Object.assign(pkg, { version: "9", license: "X", repository: undefined, bugs: "b", funding: [], os: ["aix"], bin: "x" })),
    [
      `${name}: version 9, expected 1.2.3`,
      `${name}: license X`,
      `${name}: repository.url undefined (trusted publishing needs git+https://github.com/jmrplens/arcane-mcp.git)`,
      `${name}: bugs "b", expected https://github.com/jmrplens/arcane-mcp/issues`,
      `${name}: funding [], expected ${JSON.stringify(read(packages, "linux-x64/package.json").funding)}`,
      `${name}: os aix cpu x64, expected linux/x64`,
      `${name}: a platform package carries no bin, scripts or dependencies`,
    ],
  );
  assert.deepEqual(
    linux((pkg) => {
      delete pkg.os;
      delete pkg.cpu;
      delete pkg.files;
    }),
    [`${name}: os undefined cpu undefined, expected linux/x64`, `${name}: files undefined`],
  );
  assert.deepEqual(linux((pkg) => (pkg.name = "x")), [`package linux-x64 is named x, expected ${name}`]);
  assert.deepEqual(linux((pkg) => delete pkg.cpu), [`${name}: os linux cpu undefined, expected linux/x64`]);
  assert.deepEqual(linux((_, dir) => rmSync(join(dir, "arcane-mcp"))), [
    `${name}: declares arcane-mcp, which is missing`,
    `${name}: arcane-mcp missing`,
  ]);
  const other = linux(
    (_, dir) => {
      writeFileSync(join(dir, "arcane-mcp"), "other");
      chmodSync(join(dir, "arcane-mcp"), 0o644);
    },
    { binaries: assets },
  );
  assert.equal(other.length, 3);
  assert.equal(other[0], `${name}: arcane-mcp is not executable`);
  assert.match(other[1], /: arcane-mcp is sha256 [0-9a-f]{64}, build-npm recorded [0-9a-f]{64}$/);
  assert.equal(other[2], `${name}: arcane-mcp is not the release asset arcane-mcp-linux-amd64`);

  assert.deepEqual(
    launcher((pkg, dir) => {
      Object.assign(pkg, { name: "x", mcpName: "y", bin: "cli.js", optionalDependencies: {}, scripts: {} });
      delete pkg.files;
      writeFileSync(join(dir, "README.md"), "");
      chmodSync(join(dir, "cli.js"), 0o644);
    }),
    [
      "launcher is named x",
      "launcher: mcpName y, expected io.github.jmrplens/arcane-mcp",
      'launcher: bin "cli.js"',
      "launcher: files undefined",
      "launcher: optionalDependencies {}, expected the six at 1.2.3",
      "launcher: no dependencies or scripts (nothing runs at install time)",
      "launcher: README lacks the mcp-name line",
      "launcher: cli.js is not executable",
    ],
  );
});

test("a tarball with other files, or that is not the same twice, is refused", posix, () => {
  let packs = 0;
  const packer = (dir, dest) => {
    packs += 1;
    cpSync(join(dir, "package.json"), join(dest, "p.tgz"));
    writeFileSync(join(dest, "p.tgz"), String(packs));
    return { filename: "p.tgz", size: 1, entryCount: 1, files: [{ path: "package.json" }] };
  };
  const { tarballs, problems } = checkTarballs(packages, packer);
  assert.deepEqual([tarballs.length, problems.length], [7, 14]);
  assert.deepEqual(problems.slice(0, 2), [
    "@jmrp.io/arcane-mcp-linux-x64: the tarball holds package.json, not the declared files",
    "@jmrp.io/arcane-mcp-linux-x64: two packs of the same directory differ",
  ]);
});

test("npm's report of a pack is read as npm 11 and npm 12 print it", () => {
  assert.deepEqual(reportOf('[{"filename":"a"}]'), { filename: "a" });
  assert.deepEqual(reportOf('{"@jmrp.io/arcane-mcp":{"filename":"a"}}'), { filename: "a" });
});

test("on Windows npm runs without a shell, from beside its script on PATH", posix, () => {
  const [empty, dir] = [fresh(), fresh()];
  mkdirSync(empty);
  mkdirSync(join(dir, "node_modules", "npm", "bin"), { recursive: true });
  writeFileSync(join(dir, "tool.cmd"), "");
  writeFileSync(join(dir, "node_modules", "npm", "bin", "tool-cli.js"), 'console.log(process.argv.slice(2).join("|"));\n');
  const run = (PATH, tool = "tool") => npmTool(tool, ["pack", 'a "b" & c'], { env: { PATH } }, "win32");
  assert.equal(run(`:${empty}:${dir}`), 'pack|a "b" & c\n');
  assert.throws(() => run(empty), /tool\.cmd is not on PATH/);
  assert.throws(() => run(undefined), /tool\.cmd is not on PATH/);
  assert.throws(() => npmTool("no-such-tool", [], undefined, "win32"), /no-such-tool\.cmd is not on PATH/);
});

test("a server that does not answer is stopped", posix, async () => {
  const pid = fresh();
  const silent = executable(`#!/bin/sh\necho $$ > '${pid}'\nexec sleep 60\n`);
  await assert.rejects(initialize(silent, 1500), /no answer to initialize and tools\/list within 1\.5s/);
  const runs = () => {
    try {
      return process.kill(Number(readFileSync(pid, "utf8")), 0);
    } catch {
      return false;
    }
  };
  for (let tries = 0; runs() && tries < 100; tries += 1) await setTimeout(50);
  assert.ok(!runs());
});
