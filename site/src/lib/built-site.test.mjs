// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { withPolicy } from "./after-build.mjs";
import { siteProblems } from "./built-site.mjs";
import { PERSON_ID } from "./canonical-person.mjs";
import { structuredData } from "./structured-data.mjs";

const person = { "@type": "Person", "@id": PERSON_ID, name: "N", url: "https://example.org/", sameAs: ["https://example.com/n"] };
const home = {
	descriptions: { en: "All of it", es: "Todo" },
	features: { en: ["536 actions"], es: ["536 acciones"] },
	version: "3.1.0",
	first: "2026-12-24",
	last: "2027-02-01",
};
const SITE = "https://docs.jmrp.io/arcane-mcp/";
const DAY = "2026-12-24";

/** A page as the build leaves it, before one change to its HTML. */
function page(route, { main = "", change = (html) => html } = {}) {
	const locale = route.startsWith("es/") ? "es" : "en";
	const isHome = route === "" || route === "es/";
	const data = structuredData({
		locale,
		route,
		title: "T",
		description: "D",
		person,
		trail: [{ name: "Home", route: "" }],
		...(isHome && { home }),
	});
	const hero = '<div class="hero"><p class="tagline">Words</p></div><div class="home"><div class="prose"><p>Words</p></div></div>';
	return withPolicy(
		change(
			`<!DOCTYPE html><html lang="${locale}"><head><meta charset="utf-8"/><title>T</title>` +
				`<link rel="alternate" type="text/markdown" href="/arcane-mcp/${route}index.md"/>` +
				`<script type="application/ld+json">${JSON.stringify(data)}</script></head><body>` +
				`<nav aria-label="Main"><a href="/x/">x</a></nav><main><h1>T</h1>${isHome ? hero : ""}<h2>A</h2><h3>B</h3><h2>C</h2>${main}</main>` +
				`<footer><time datetime="${DAY}T01:02:03.000Z">d</time></footer></body></html>`,
		),
		route,
	);
}

const twin = (route, text = "Text.") => `# T\n\nD\n\nSource: ${SITE}${route}\nUpdated: ${DAY}\n\n---\n\n${text}\n`;

/** The files of a site with nothing wrong. */
const site = () => ({
	"index.html": page(""),
	"index.md": twin(""),
	"es/index.html": page("es/"),
	"es/index.md": twin("es/"),
	"faq/index.html": page("safety/").replaceAll("safety/", "faq/"),
	"faq/index.md": twin("faq/"),
	"404.html": withPolicy('<meta charset="utf-8"/><main><h1>404</h1></main><footer></footer>', "404"),
	"robots.txt": "",
});

/** What is wrong with that site after some of its files change; null leaves one out. */
async function problems(t, changes = {}, fewest = 4) {
	const dist = mkdtempSync(join(tmpdir(), "built-site-"));
	t.after(() => rmSync(dist, { recursive: true }));
	for (const [name, text] of Object.entries({ ...site(), ...changes })) {
		if (text === null) continue;
		mkdirSync(dirname(join(dist, name)), { recursive: true });
		writeFileSync(join(dist, name), text);
	}
	const found = await siteProblems(dist, fewest);
	return found.problems;
}

/** The problems of a page of the site after one change to it. */
const inPage = async (t, options) => {
	const [route, name] = ["safety/", "safety/index.html"];
	const found = await problems(t, { [name]: page(route, options), [`${route}index.md`]: twin(route) });
	return found.map((problem) => problem.replace(`${name}: `, ""));
};

test("a site in order has no problem", async (t) => {
	assert.deepEqual(await problems(t), []);
	assert.deepEqual(await inPage(t), []);
});

test("a build with few pages is not the site", async (t) => {
	assert.deepEqual(await problems(t, {}, 5), ["only 4 pages in dist/: build the site first"]);
});

test("the outline of a page has one h1, first, and skips no level", async (t) => {
	const heading = (level) => ({ change: (html) => html.replaceAll("h1>", `h${level}>`) });
	assert.deepEqual(await inPage(t, heading(2)), ["the first heading is h2, not h1", "there is not exactly one h1"]);
	assert.deepEqual(await inPage(t, { main: "<h1>Again</h1>" }), ["there is not exactly one h1"]);
	assert.deepEqual(await inPage(t, { main: "<h4>Deep</h4>" }), ["h4 follows h2"]);
	assert.deepEqual(await inPage(t, { main: '<h4 id="deep">Deep</h4>' }), ["h4 follows h2"]);
	// Only the headings of its content: not the menu's, before it, nor the footer's.
	const around = (html) => html.replace("<main>", "<h3>Menu</h3><main>").replace("</main>", "</main><h1>Site</h1><h6>Foot</h6>");
	assert.deepEqual(await inPage(t, { change: around }), []);
});

test("a link, a button and a nav have a name", async (t) => {
	const long = `<a href="/${"long/".repeat(30)}`;
	const main =
		'<a href="/a/"></a><button><svg></svg> &nbsp;</button><nav></nav><nav class="aria-label"></nav>' +
		`${long}"></a>` +
		'<a href="/b/">b</a><a href="/c/"><img src="/c.png" alt="the c"></a><a href="/d/" title="the d"></a>' +
		'<button aria-label="the e"></button><nav class="g" aria-labelledby="f"></nav>';
	assert.deepEqual(await inPage(t, { main }), [
		"a <nav> has no label",
		"a <nav> has no label",
		'no name on <a href="/a/"></a>',
		"no name on <button><svg></svg> &nbsp;</button>",
		`no name on ${long.slice(0, 100)}`,
	]);
});

test("a figure's name is shown in code and nowhere else", async (t) => {
	assert.deepEqual(await inPage(t, { main: "<pre>%%i</pre><code>%%actions%%</code>" }), []);
	assert.deepEqual(await inPage(t, { main: "<pre class='x'>for %%i in</pre> 100%% <code>a</code>b" }), []);
	assert.deepEqual(await inPage(t, { main: "<p>%%actions%%</p>" }), ["it shows a figure's name"]);
	assert.deepEqual(await inPage(t, { main: "<p>%%actions</p><code>a</code>b" }), ["it shows a figure's name"]);
	const long = `and %%actions%% ${"a".repeat(100)}`;
	assert.deepEqual(await problems(t, { "faq/index.md": twin("faq/", `\`%%i\` ${long}`) }), [
		`faq/index.html: its twin shows a figure's name: ${long.slice(0, 80)}`,
	]);
});

test("a page allows each of its scripts", async (t) => {
	const { "faq/index.html": faq } = site();
	assert.deepEqual(await problems(t, { "faq/index.html": faq.replace("</main>", "</main><script>a()</script>") }), [
		"faq/index.html: its policy lacks one of its scripts",
	]);
	assert.deepEqual(await problems(t, { "faq/index.html": faq.replace("Content-Security-Policy", "x") }), [
		"faq/index.html: no policy for its scripts",
	]);
	// The charset's element can be written without its bar.
	assert.deepEqual(await problems(t, { "faq/index.html": faq.replace('"utf-8"/>', '"utf-8">') }), []);
});

test("a page has a twin that opens as it should, and a twin has a page", async (t) => {
	const after = async (text) => (await problems(t, { "faq/index.md": text })).join("\n");
	const opening = "faq/index.html: its twin does not open with title, description, source and date, or is empty";
	assert.equal(await after(null), "faq/index.html: no Markdown twin (index.md)");
	assert.equal(await after(twin("faq/", " ")), opening);
	assert.equal(await after(twin("other/")), opening);
	assert.equal(await after(twin("faq/").slice(2)), opening);
	assert.equal(await after(`A ${twin("faq/")}`), opening);
	assert.equal(await after(twin("faq/").replace(/^Updated.*\n/m, "")), opening);
	// The text may show how a twin opens.
	assert.equal(await after(twin("faq/", twin("faq/", "").trimEnd())), "");
	const link = `[It](/arcane-mcp/a/) ${"a".repeat(100)}`;
	assert.equal(
		await after(twin("faq/", `\`x\` ${link}`)),
		`faq/index.html: its twin has a link without the site: ${link.slice(0, 80)}`,
	);
	assert.deepEqual(await problems(t, { "gone/index.md": twin("gone/") }), ["gone/index.md: a twin with no page"]);
	const cmd = { "cmd/index.html": page("safety/").replaceAll("safety/", "cmd/"), "cmd/index.md": twin("cmd/") };
	assert.deepEqual(await problems(t, cmd), []);
	const { "faq/index.html": faq } = site();
	assert.deepEqual(await problems(t, { "faq/index.html": faq.replace('type="text/markdown"', "") }), [
		"faq/index.html: its twin is not linked",
	]);
	// A page that shows no day has a twin without one.
	const undated = { "faq/index.html": faq.replace("<time", "<b"), "faq/index.md": twin("faq/").replace(/^Updated.*\n/m, "") };
	assert.deepEqual(await problems(t, undated), []);
});

test("the structured data is that of its page, and the 404 page has none", async (t) => {
	const { "404.html": lost, "es/index.html": spanish } = site();
	assert.deepEqual(await problems(t, { "404.html": `${lost}<script type="application/ld+json">{}</script>` }), [
		"404.html: it has structured data and is no page of the site",
	]);
	const found = await problems(t, {
		"es/index.html": spanish.replace("3.1.0", "3.0.0").replace("</main>", "").replace('class="tagline"', ""),
	});
	assert.deepEqual(found, [
		"es/index.html: nothing to read aloud at .hero .tagline",
		"/es/ and / differ on https://github.com/jmrplens/arcane-mcp#software: softwareVersion",
	]);
});

/** What check-dist.mjs says of a build with these files. */
function checkDist(t, files) {
	const root = mkdtempSync(join(tmpdir(), "check-dist-"));
	t.after(() => rmSync(root, { recursive: true }));
	mkdirSync(join(root, "dist"));
	for (const [name, text] of Object.entries(files)) {
		mkdirSync(dirname(join(root, "dist", name)), { recursive: true });
		writeFileSync(join(root, "dist", name), text);
	}
	const script = fileURLToPath(new URL("../../scripts/check-dist.mjs", import.meta.url));
	return spawnSync(process.execPath, [script], { cwd: root, encoding: "utf8" });
}

test("check-dist.mjs fails on what is no build of the site", (t) => {
	const { status, stdout, stderr } = checkDist(t, {});
	assert.deepEqual([status, stdout], [1, ""]);
	assert.match(stderr, /^only 0 pages in dist\/: build the site first$/m);
});

test("check-dist.mjs accepts a build in order", (t) => {
	const more = Array.from({ length: 96 }, (_, i) => `p${i}/`);
	const pages = more.flatMap((route) => [
		[`${route}index.html`, page("safety/").replaceAll("safety/", route)],
		[`${route}index.md`, twin(route)],
	]);
	const { status, stdout, stderr } = checkDist(t, { ...site(), ...Object.fromEntries(pages) });
	const said = "built site: 100 pages with their outline, names, twins, script policy and structured data in order\n";
	assert.deepEqual([status, stdout, stderr], [0, said, ""]);
});
