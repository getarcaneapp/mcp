// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { filled } from "../data/home/content.ts";
import { figure } from "./figures.mjs";
import { withoutTags } from "./html.mjs";
import { remarkLocaleLinks } from "./locale-links.mjs";
import { pageTwins } from "./page-twins.mjs";
import { publishLlms } from "./publish-llms.mjs";
import { homeProblems, twinProblems } from "./home-twins.mjs";

/** A directory with these files, each with its own path as its text. */
function files(t, ...names) {
	const root = mkdtempSync(join(tmpdir(), "site-checks-"));
	t.after(() => rmSync(root, { recursive: true }));
	for (const name of names) {
		mkdirSync(dirname(join(root, name)), { recursive: true });
		writeFileSync(join(root, name), name);
	}
	return root;
}

/** Runs one of scripts/ from a directory, as `pnpm run` does from site/; options are Node's. */
function run(script, cwd, ...options) {
	const path = fileURLToPath(new URL(`../../scripts/${script}`, import.meta.url));
	return spawnSync(process.execPath, [...options, path], { cwd, encoding: "utf8" });
}

test("a tag is a space, and what is not a tag stays", () => {
	assert.equal(withoutTags('a<b class="x">b</b>c'), "a b c");
	assert.equal(withoutTags("1 < 2"), "1 < 2");
	assert.equal(withoutTags("a > b"), "a   b");
	assert.equal(withoutTags("<".repeat(100_000)).length, 100_000);
});

test("a page without its twin is found in either language", (t) => {
	const docs = files(t, "index.mdx", "faq.md", "install/npm.md", "es/index.mdx", "es/faq.mdx", "es/old/page.md", "es/notes.txt", "a.md.txt");
	assert.deepEqual(pageTwins(docs), {
		pages: 3,
		problems: ["missing Spanish twin: es/install/npm", "Spanish page without English original: es/old/page"],
	});
	// In the order of their names, whatever the depth of each; and only the end of a name is its extension.
	assert.deepEqual(pageTwins(files(t, "z.md", "b/c.md", "a.md.notes.md")).problems, [
		"missing Spanish twin: es/a.md.notes",
		"missing Spanish twin: es/b/c",
		"missing Spanish twin: es/z",
	]);
});

test("check-i18n-parity.mjs looks at the pages of the site it runs in", (t) => {
	const docs = "src/content/docs";
	const good = run("check-i18n-parity.mjs", files(t, `${docs}/faq.md`, `${docs}/es/faq.md`));
	assert.deepEqual([good.status, good.stdout, good.stderr], [0, "i18n parity: 1 pages, each with its Spanish twin\n", ""]);
	const bad = run("check-i18n-parity.mjs", files(t, `${docs}/a.md`, `${docs}/b.md`));
	assert.deepEqual([bad.status, bad.stdout, bad.stderr], [1, "", "missing Spanish twin: es/a\nmissing Spanish twin: es/b\n"]);
});

test("the llms files go to the site's root, and a missing one is a problem", (t) => {
	const root = files(t, "llms.txt", "llms-full.txt", "public/x");
	assert.deepEqual(publishLlms(root, join(root, "public")), [
		"missing llms-medium.txt at the repository root: run go run ./cmd/gen_llms",
	]);
	assert.equal(readFileSync(join(root, "public/llms-full.txt"), "utf8"), "llms-full.txt");
});

test("copy-llms.mjs takes them from the repository of the site it runs in", (t) => {
	const root = files(t, "llms.txt", "llms-medium.txt", "llms-full.txt", "site/public/x");
	const { status, stdout } = run("copy-llms.mjs", join(root, "site"));
	assert.deepEqual([status, stdout], [0, "published llms.txt, llms-medium.txt, llms-full.txt\n"]);
	assert.equal(readFileSync(join(root, "site/public/llms.txt"), "utf8"), "llms.txt");
});

test("check-home.mjs accepts the landing pages as they are", () => {
	const { status, stdout, stderr } = run("check-home.mjs", tmpdir());
	assert.equal(stderr, "");
	assert.deepEqual([status, stdout], [0, "landing pages: English and Spanish are twins, and no figure is typed\n"]);
});

test("check-home.mjs refuses a figure that stats.json does not have, in either page", () => {
	for (const page of ["en", "es"]) {
		// Loaded before the script: that page alone names another figure.
		const preload = `
			import { registerHooks } from "node:module";
			registerHooks({
				load(url, context, next) {
					const loaded = next(url, context);
					if (!url.endsWith("/data/home/${page}.ts")) return loaded;
					return { ...loaded, source: String(loaded.source).replace("{actions}", "{no.such}") };
				},
			});`;
		const { status, stdout, stderr } = run("check-home.mjs", tmpdir(), "--import", `data:text/javascript,${encodeURIComponent(preload)}`);
		assert.deepEqual([status, stdout], [1, ""]);
		assert.match(stderr, /Error: stats\.json has no figure no\.such\n/);
	}
});

test("landing pages with the same fields, figures, links and code are twins", () => {
	const english = {
		locale: "en",
		body: ['{actions} of <a href="/arcane-mcp/faq/#a">it</a>, {tools}'],
		href: "https://x/",
		code: "a",
	};
	const spanish = {
		locale: "es",
		body: ['{tools} y {actions} de <a href="/arcane-mcp/es/faq/#b">eso</a>'],
		href: "https://x/",
		code: "a",
	};
	assert.deepEqual(twinProblems(english, spanish), []);
	assert.deepEqual(twinProblems({ note: null }, { note: null }), []);
});

test("a difference between the landing pages is named with its field", () => {
	const problems = (english, spanish) => twinProblems(english, spanish).join("\n");
	assert.equal(problems({ lead: "{actions}" }, { lead: "{tools}" }), "lead: figures {actions} and {tools}");
	assert.equal(problems({ lead: "{b} {a}" }, { lead: "x" }), "lead: figures {a} {b} and ");
	assert.equal(problems({ href: "/arcane-mcp/a/" }, { href: "/arcane-mcp/a/" }), "href: links /arcane-mcp/a/, want /arcane-mcp/es/a/");
	assert.equal(problems({ a: { lead: '<a href="/x/">x</a>' } }, { a: { lead: "x" } }), "a.lead: links none, want /x/");
	assert.equal(problems({ lead: "x" }, { lead: '<a href="/x/">x</a>' }), "lead: links /x/, want none");
	assert.equal(problems({ code: "a" }, { code: "b" }), "code: the code samples differ");
	assert.equal(problems({ items: ["a", "b"] }, { items: ["a"] }), "items.1: string in English, undefined in Spanish");
	assert.equal(problems({}, { more: "a" }), "more: undefined in English, string in Spanish");
	assert.equal(problems({ items: ["a"] }, { items: { 0: "a" } }), "items: object in English, object in Spanish");
	assert.equal(problems({ a: { b: "x" } }, { a: null }), "a.b: string in English, undefined in Spanish");
	assert.equal(problems({ a: null }, { a: { b: "x" } }), "a.b: undefined in English, string in Spanish");
	assert.match(problems({ a: { locale: "en" } }, { a: { locale: 1 } }), /^a\.locale: string/);
});

test("the check of the landing pages says where they differ and which numbers are typed", () => {
	assert.deepEqual(homeProblems({ lead: "7", body: "a" }, { lead: "8" }), [
		"landing pages differ at body: string in English, undefined in Spanish",
		'landing page en.lead: a number is typed in "7": write the {path} of a figure in src/data/stats.json',
		'landing page es.lead: a number is typed in "8": write the {path} of a figure in src/data/stats.json',
	]);
});

test("a landing page is filled in whole, and what is no text stays", () => {
	const content = { locale: "es", rows: [["{tokens.meta}", null]], item: { code: undefined, count: 5, shown: true } };
	assert.deepEqual(filled(content), { ...content, rows: [[figure("tokens.meta", "es"), null]] });
});

test("a link of a Spanish page goes to the Spanish page", () => {
	const link = (url, type = "link") => ({ type, url });
	const card = (name, value, type = "mdxJsxFlowElement") => ({ type, attributes: [{ name, value }] });
	const tree = () => ({
		type: "root",
		children: [
			{ type: "paragraph", children: [link("/arcane-mcp/faq/"), link("/arcane-mcp/es/faq/"), link("https://x/")] },
			link("/arcane-mcp/a/", "definition"),
			link("/arcane-mcp/a.png", "image"),
			card("href", "/arcane-mcp/b/"),
			card("link", "/arcane-mcp/c/", "mdxJsxTextElement"),
			card("title", "/arcane-mcp/d/"),
			card("href", { type: "mdxJsxAttributeValueExpression" }),
		],
	});
	const plugin = remarkLocaleLinks("/arcane-mcp");
	const spanish = tree();
	plugin(spanish, { history: [String.raw`C:\site\src\content\docs\es\faq.md`] });
	const [paragraph, definition, image, ...cards] = spanish.children;
	assert.deepEqual(
		[...paragraph.children, definition, image].map(({ url }) => url),
		["/arcane-mcp/es/faq/", "/arcane-mcp/es/faq/", "https://x/", "/arcane-mcp/es/a/", "/arcane-mcp/a.png"],
	);
	assert.deepEqual(
		cards.map(({ attributes: [{ value }] }) => value),
		["/arcane-mcp/es/b/", "/arcane-mcp/es/c/", "/arcane-mcp/d/", { type: "mdxJsxAttributeValueExpression" }],
	);
	for (const history of [["/site/src/content/docs/faq.md"], []]) {
		const english = tree();
		plugin(english, { history });
		assert.deepEqual(english, tree());
	}
});
