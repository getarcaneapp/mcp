// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

import { afterBuild, dayOf, finish, scriptHashes, withPolicy, withUpdated } from "./after-build.mjs";

const sha = (text) => `'sha256-${createHash("sha256").update(text).digest("base64")}'`;
const page = (body, foot = "") =>
	`<!DOCTYPE html><html><head><meta charset="utf-8"/><title>t</title></head><body>${body}<footer>${foot}</footer></body></html>`;

test("the scripts a browser runs are hashed as written, and no other", () => {
	const html = page(
		'<script> a() </script><script type="module">b()</script><script TYPE=module>c()\n</script\t\n x>' +
			'<script data-src="y" title="a > b">d()</script><script title="type=\'application/json\' src=x">e()</script>' +
			'<script src="/x.js"></script><script type="application/ld+json">{}</script><script-x>f()</script-x>',
	);
	assert.deepEqual(
		scriptHashes(html),
		[" a() ", "b()", "c()\n", "d()", "e()"].map(sha).sort(),
	);
});

test("a script of any type that a browser runs or takes orders from is hashed", () => {
	const runs = [
		"module",
		"importmap",
		"speculationrules",
		"text/javascript",
		"text/ecmascript",
		"application/javascript",
		"application/ecmascript",
	];
	const never = ["application/ld+json", "text/plain", "text/javascript2", " "];
	const written = (type) => [`type="${type}"`, `type='${type}'`, `type="${type.toUpperCase()}"`, `async type=${type} defer`, `type = "${type}"`];
	for (const attrs of [...runs.flatMap(written), 'type=""', "type=''", "type", ""]) {
		assert.deepEqual(scriptHashes(page(`<script ${attrs}>a()</script>`)), [sha("a()")], attrs);
	}
	for (const attrs of [...never.flatMap((type) => written(type).slice(0, 3)), "type=application/ld+json", "async type=text/plain defer"]) {
		assert.deepEqual(scriptHashes(page(`<script ${attrs}>a()</script>`)), [], attrs);
	}
});

test("a script's start tag ends where its quotes allow", () => {
	for (const attrs of ["title='a > b'", 'title="it\'s > b"', "title='a \"b\" > c' type='module'"]) {
		assert.deepEqual(scriptHashes(page(`<script ${attrs}>a()</script>`)), [sha("a()")], attrs);
	}
	assert.deepEqual(scriptHashes(page("<script title='x' src>a()</script><script title='src=y\n' src='/x.js'>b()</script>")), []);
});

test("a script with an empty src or without its end tag does not run", () => {
	assert.deepEqual(scriptHashes(page("<script src=>a()</script><script async src= ></script><script async>b()</script>")), [sha("b()")]);
	assert.deepEqual(scriptHashes("<script>a()</script><script>b()"), [sha("a()")]);
});

test("the policy goes right after the charset and allows no inline script by name", () => {
	const out = withPolicy(page("<script>a()</script>"), "p");
	assert.ok(
		out.includes(
			`<meta charset="utf-8"/><meta http-equiv="Content-Security-Policy" content="script-src 'self' 'wasm-unsafe-eval' ${sha("a()")}"/><title>`,
		),
	);
	assert.ok(!out.includes("unsafe-inline"));
});

test("a page the policy cannot govern stops the build", () => {
	assert.throws(() => withPolicy("<head></head>", "p"), /p has no <meta charset/);
	assert.throws(() => withPolicy('<script>a()</script><meta charset="utf-8">', "p"), /script before/);
	assert.throws(() => withPolicy(withPolicy(page(""), "p"), "p"), /already has/);
	assert.throws(() => withPolicy(page("<meta http-equiv=content-security-policy content=x>"), "p"), /already has/);
});

test("only the line that names the source is dated", () => {
	const twin = "# T\n\nSee Source: x\n\nSource: https://x/faq/\n\n---\n\nSource: y\n";
	assert.equal(withUpdated(twin, "2026-12-24"), twin.replace("/faq/", "/faq/\nUpdated: 2026-12-24"));
	assert.equal(withUpdated(twin, undefined), twin);
});

test("a page's day is the one its footer shows", () => {
	const time = '<time datetime="2026-12-24T01:02:03.000Z">';
	assert.equal(dayOf(page("", time)), "2026-12-24");
	assert.equal(dayOf(page(time)), undefined);
});

test("the sitemap and the twin take the day of the page", () => {
	const dist = mkdtempSync(join(tmpdir(), "after-build-"));
	try {
		const root = "https://x/base/";
		mkdirSync(join(dist, "faq"));
		writeFileSync(join(dist, "index.html"), page(""));
		writeFileSync(join(dist, "404.html"), page(""));
		writeFileSync(join(dist, "faq/index.html"), page("", '<time datetime="2026-12-24T01:02:03.000Z">'));
		writeFileSync(join(dist, "index.md"), "# H\n\nd\n\nSource: x\n\n---\n");
		writeFileSync(join(dist, "faq/index.md"), "# F\n\nd\n\nSource: x\n\n---\n\nSource: y\n");
		writeFileSync(join(dist, "sitemap-0.xml"), `<url><loc>${root}</loc></url><url><loc>${root}faq/</loc></url>`);
		assert.deepEqual(finish(dist, root), { pages: 3, dated: 1 });
		const read = (name) => readFileSync(join(dist, name), "utf8");
		assert.equal(
			read("sitemap-0.xml"),
			`<url><loc>${root}</loc></url><url><loc>${root}faq/</loc><lastmod>2026-12-24</lastmod></url>`,
		);
		assert.equal(read("faq/index.md"), "# F\n\nd\n\nSource: x\nUpdated: 2026-12-24\n\n---\n\nSource: y\n");
		assert.equal(read("index.md"), "# H\n\nd\n\nSource: x\n\n---\n");
		assert.match(read("404.html"), /Content-Security-Policy/);
	} finally {
		rmSync(dist, { recursive: true });
	}
});

test("only the sitemaps' pages are dated, and a script is hashed after any text", () => {
	const dist = mkdtempSync(join(tmpdir(), "after-build-"));
	try {
		const root = "https://x/";
		const xml = `<url><loc>${root}</loc></url>`;
		writeFileSync(join(dist, "index.html"), page("<p>Añadió</p><script>a()</script>", '<time datetime="2026-12-24T01:02:03.000Z">'));
		const others = ["old-sitemap-0.xml", "sitemap-0.xml.txt", "sitemap-index.xml"];
		for (const name of ["sitemap-10.xml", ...others]) writeFileSync(join(dist, name), xml);
		finish(dist, root);
		const read = (name) => readFileSync(join(dist, name), "utf8");
		assert.equal(read("sitemap-10.xml"), `<url><loc>${root}</loc><lastmod>2026-12-24</lastmod></url>`);
		for (const name of others) assert.equal(read(name), xml, name);
		assert.match(read("index.html"), /<p>Añadió<\/p>/);
		assert.ok(read("index.html").includes(` ${sha("a()")}"`));
	} finally {
		rmSync(dist, { recursive: true });
	}
});

test("the integration finishes the build and says what it did", () => {
	const dist = mkdtempSync(join(tmpdir(), "after-build-"));
	try {
		writeFileSync(join(dist, "index.html"), page("", '<time datetime="2026-12-24T01:02:03.000Z">'));
		const said = [];
		const { name, hooks } = afterBuild("https://x/base/");
		hooks["astro:build:done"]({ dir: pathToFileURL(`${dist}/`), logger: { info: (message) => said.push(message) } });
		assert.equal(name, "after-build");
		assert.deepEqual(said, ["1 pages allow their own inline scripts; 1 dated in the sitemap"]);
		assert.match(readFileSync(join(dist, "index.html"), "utf8"), /Content-Security-Policy/);
	} finally {
		rmSync(dist, { recursive: true });
	}
});
