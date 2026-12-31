// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { test } from "node:test";

import { figure } from "./figures.mjs";

// Astro gives a route and a middleware these modules while it builds. Here
// they are the least that src/routeData.ts and src/pages/ ask of them.
const entries = [];
globalThis.testEntries = entries;
const modules = {
	"astro:content": 'export const getCollection = async (name) => (name === "docs" ? globalThis.testEntries : []);',
	"@astrojs/starlight/route-data": "export const defineRouteMiddleware = (middleware) => middleware;",
};
registerHooks({
	resolve: (specifier, context, next) =>
		Object.hasOwn(modules, specifier)
			? { url: `data:text/javascript,${encodeURIComponent(modules[specifier])}`, shortCircuit: true }
			: next(specifier, context),
});
const { onRequest } = await import("../routeData.ts");
const { GET, getStaticPaths } = await import("../pages/[...path].md.ts");

test("a landing page has the menu, and a description has its figures", () => {
	const route = (template) => ({
		entry: { data: { template } },
		hasSidebar: false,
		lang: "es",
		head: [
			{ tag: "meta", attrs: { name: "description", content: "%%tokens.meta%% tokens" } },
			{ tag: "meta", attrs: { content: true } },
			{ tag: "title", content: "%%tokens.meta%%" },
		],
	});
	const splash = route("splash");
	onRequest({ locals: { starlightRoute: splash } });
	assert.equal(splash.hasSidebar, true);
	assert.equal(splash.head[0].attrs.content, `${figure("tokens.meta", "es")} tokens`);
	assert.deepEqual(splash.head.slice(1), route().head.slice(1));
	const page = route("doc");
	onRequest({ locals: { starlightRoute: page } });
	assert.equal(page.hasSidebar, false);
});

/** The text of the twin of a page of the site. */
async function twinOf(entry) {
	entries.splice(0, entries.length, entry);
	const [{ params, props }] = await getStaticPaths();
	const response = GET({ props });
	assert.equal(response.headers.get("content-type"), "text/markdown; charset=utf-8");
	return { path: params.path, text: await response.text() };
}

test("each page has a twin at its path", async () => {
	const page = (id, body, filePath) => ({ id, body, filePath, data: { title: "T", description: "D" } });
	const head = (route) => `# T\n\nD\n\nSource: https://getarcaneapp.github.io/mcp/${route}\n\n---\n\n`;
	const faq = await twinOf(page("faq", "<!-- gone -->\n\n:::note\nText\n:::", "faq.md"));
	assert.equal(faq.path, "faq/index");
	assert.equal(faq.text, `${head("faq/")}> **Note**\n>\n> Text\n`);
	// Only an .mdx page has imports.
	const source = "import A from 'a'\n\n:::note\nText\n:::";
	const spanish = await twinOf(page("es/faq", source, "es/faq.mdx"));
	assert.equal(spanish.path, "es/faq/index");
	assert.equal(spanish.text, `${head("es/faq/")}> **Nota**\n>\n> Text\n`);
	assert.equal((await twinOf(page("a", source))).text, `${head("a/")}import A from 'a'\n\n> **Note**\n>\n> Text\n`);
	const empty = await twinOf({ id: "empty", data: { title: "T" } });
	assert.equal(empty.text, "# T\n\n\n\nSource: https://getarcaneapp.github.io/mcp/empty/\n\n---\n\n\n");
});

test("the twin of a landing page has the hero and the page's sections", async () => {
	const actions = ["a", "b"].map((name) => ({ text: name, link: `/mcp/${name}/` }));
	const links = "- [a](https://getarcaneapp.github.io/mcp/a/)\n- [b](https://getarcaneapp.github.io/mcp/b/)\n\n## ";
	const english = await twinOf({ id: "index", data: { title: "T", description: "D", hero: { tagline: "Words", actions } } });
	assert.equal(english.path, "index");
	assert.ok(english.text.startsWith(`# T\n\nD\n\nSource: https://getarcaneapp.github.io/mcp/\n\n---\n\nWords\n\n${links}`));
	assert.match(english.text, /Connect it to Claude Code/);
	const spanish = await twinOf({ id: "es", data: { title: "T", description: "D", hero: { actions } } });
	assert.equal(spanish.path, "es/index");
	assert.ok(spanish.text.startsWith(`# T\n\nD\n\nSource: https://getarcaneapp.github.io/mcp/es/\n\n---\n\n\n\n${links}`));
	assert.match(spanish.text, /Conéctalo a Claude Code/);
});
