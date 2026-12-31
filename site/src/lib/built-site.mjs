// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// The checks of the built site that scripts/check-dist.mjs runs: what no
// validator of HTML looks at and nobody would see missing in a browser. Its
// header lists them.
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { Parser, StaticConfigLoader } from "html-validate";
import { dayOf, scriptHashes } from "./after-build.mjs";
import { PERSON_ID } from "./canonical-person.mjs";
import { filesUnder, routeOf } from "./files.mjs";
import { withoutTags } from "./html.mjs";
import { outsideCode } from "./markdown.mjs";
import { dataProblems, graphOf, sharedProblems } from "./structured-data.mjs";

const SITE = "https://docs.jmrp.io/arcane-mcp/";
const POLICY = /<meta charset="utf-8"\/?><meta http-equiv="Content-Security-Policy" content="([^"]*)"/;

/** The text of the first element a CSS selector finds. It parses the page, so only the pages that ask pay. */
function textIn(html, config) {
	let tree;
	return (selector) => {
		tree ??= new Parser(config).parseHtml(html);
		return tree.querySelector(selector)?.textContent;
	};
}

/** A name for assistive technology, as far as the markup says. */
function named(attrs, inner) {
	const text = withoutTags(inner).replace(/&[a-z#0-9]+;/gi, "").trim();
	return Boolean(text) || /\s(?:aria-label(?:ledby)?|title)="[^"]+"/.test(attrs) || /<img[^>]*\salt="[^"]+"/.test(inner);
}

function outlineProblems(html) {
	const problems = [];
	const main = html.slice(html.indexOf("<main"), html.indexOf("</main>"));
	const levels = [...main.matchAll(/<h([1-6])[\s>]/g)].map(([, level]) => Number(level));
	if (levels[0] !== 1) problems.push(`the first heading is h${levels[0]}, not h1`);
	if (levels.filter((level) => level === 1).length !== 1) problems.push("there is not exactly one h1");
	levels.forEach((level, i) => {
		if (i && level > levels[i - 1] + 1) problems.push(`h${level} follows h${levels[i - 1]}`);
	});
	for (const [, attrs] of html.matchAll(/<nav\b([^>]*)>/g)) {
		if (!/\saria-label(?:ledby)?=/.test(attrs)) problems.push("a <nav> has no label");
	}
	for (const [tag, , attrs, inner] of html.matchAll(/<(a|button)(\b[^>]*)>([\s\S]*?)<\/\1>/g)) {
		if (!named(attrs, inner)) problems.push(`no name on ${tag.slice(0, 100)}`);
	}
	return problems;
}

function twinProblems(dist, html, route) {
	const file = join(dist, route, "index.md");
	if (!existsSync(file)) return ["no Markdown twin (index.md)"];
	const problems = [];
	if (!html.includes(`type="text/markdown" href="/arcane-mcp/${route}index.md"`)) problems.push("its twin is not linked");
	const text = readFileSync(file, "utf8");
	const day = dayOf(html);
	const updated = day ? `Updated: ${day}\n` : "";
	const head = `\n\nSource: ${SITE}${route}\n${updated}\n---\n\n`;
	const body = text.split(head).slice(1).join(head);
	if (!/^# \S/.test(text) || !body.trim()) {
		problems.push("its twin does not open with title, description, source and date, or is empty");
	}
	outsideCode(text, (part) => {
		if (part.includes("%%")) problems.push(`its twin shows a figure's name: ${part.trim().slice(0, 80)}`);
		if (/\]\(\//.test(part)) problems.push(`its twin has a link without the site: ${part.trim().slice(0, 80)}`);
		return part;
	});
	return problems;
}

function policyProblems(html) {
	const policy = POLICY.exec(html)?.[1];
	if (!policy) return ["no policy for its scripts"];
	return scriptHashes(html).some((hash) => !policy.includes(hash)) ? ["its policy lacks one of its scripts"] : [];
}

/** What is wrong with one page, other than its structured data. */
function pageProblems(html) {
	const problems = [...outlineProblems(html), ...policyProblems(html)];
	const outside = html.split(/<(pre|code)\b[\s\S]*?<\/\1>/);
	if (outside.some((part) => /%%[a-z]/.test(part))) problems.push("it shows a figure's name");
	return problems;
}

/**
 * Checks a build.
 * @param {string} dist its directory
 * @param {number} fewest how many pages it has at least: with less, it is not the site
 * @returns {Promise<{ pages: number, problems: string[] }>}
 */
export async function siteProblems(dist, fewest = 100) {
	const config = await new StaticConfigLoader().getConfigFor(dist);
	const files = filesUnder(dist);
	const pages = files.filter((name) => name.endsWith(".html"));
	const problems = [];
	const graphs = new Map();
	for (const name of pages) {
		const html = readFileSync(join(dist, name), "utf8");
		const found = pageProblems(html);
		const route = routeOf(name);
		if (route !== name) {
			found.push(
				...twinProblems(dist, html, route),
				...dataProblems(html, { route, personId: PERSON_ID, textAt: textIn(html, config) }),
			);
			graphs.set(route, graphOf(html).graph);
		} else if (html.includes("application/ld+json")) found.push("it has structured data and is no page of the site");
		problems.push(...found.map((problem) => `${name}: ${problem}`));
	}
	problems.push(...sharedProblems(graphs, PERSON_ID));
	for (const name of files.filter((file) => file.endsWith("index.md"))) {
		if (!pages.includes(name.replace(/md$/, "html"))) problems.push(`${name}: a twin with no page`);
	}
	if (pages.length < fewest) problems.push(`only ${pages.length} pages in dist/: build the site first`);
	return { pages: pages.length, problems };
}
