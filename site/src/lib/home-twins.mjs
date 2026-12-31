// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Compares the two landing pages (src/data/home/en.ts and es.ts), for
// scripts/check-home.mjs: the same fields and as many items in each list, the
// same figures named in each text, the Spanish pages of the ones the English
// page links, and the same code samples.
import { typedFigures } from "./typed-figures.mjs";

const BASE = "/arcane-mcp/";

/** A list as one text, whatever its order. */
const inOrder = (names) => names.toSorted((a, b) => a.localeCompare(b)).join(" ");

const figures = (text) => inOrder(text.match(/\{[a-zA-Z0-9.]+\}/g) ?? []);
const page = (url) => url.split("#", 1)[0];
const toSpanish = (url) => (url.startsWith(BASE) ? url.replace(BASE, `${BASE}es/`) : url);

/** The addresses in a field: itself, or the ones its HTML links. */
const addresses = (field, text) =>
	field === "href" ? [text] : [...text.matchAll(/href="([^"]+)"/g)].map(([, url]) => url);

function textProblems(english, spanish, at) {
	const field = at.split(".").at(-1);
	const problems = [];
	const [named, twin] = [english, spanish].map(figures);
	if (named !== twin) problems.push(`${at}: figures ${named} and ${twin}`);
	const want = inOrder(addresses(field, english).map((url) => page(toSpanish(url))));
	const got = inOrder(addresses(field, spanish).map(page));
	if (want !== got) problems.push(`${at}: links ${got || "none"}, want ${want || "none"}`);
	if (field === "code" && english !== spanish) problems.push(`${at}: the code samples differ`);
	return problems;
}

/**
 * Where the Spanish page is not the English one's twin, a line for each field.
 * @param {unknown} english the page's content, or a part of it
 * @param {unknown} spanish
 * @param {string} at where they are: "", "figures.items.0.value"
 * @returns {string[]}
 */
export function twinProblems(english, spanish, at = "") {
	if (typeof english !== typeof spanish || Array.isArray(english) !== Array.isArray(spanish)) {
		return [`${at}: ${typeof english} in English, ${typeof spanish} in Spanish`];
	}
	if (typeof english === "string") return textProblems(english, spanish, at);
	const fields = new Set([english, spanish].flatMap((part) => Object.keys(part ?? {})));
	return [...fields].flatMap((field) => twinProblems(english?.[field], spanish?.[field], at ? `${at}.${field}` : field));
}

/**
 * What is wrong with the two landing pages: where they differ, and each number
 * typed by hand in either.
 * @param {import("../data/home/content.ts").HomeContent} english
 * @param {import("../data/home/content.ts").HomeContent} spanish
 * @returns {string[]}
 */
export const homeProblems = (english, spanish) => [
	...twinProblems(english, spanish).map((problem) => `landing pages differ at ${problem}`),
	...[...typedFigures(english, "en"), ...typedFigures(spanish, "es")].map(
		(problem) => `landing page ${problem}: write the {path} of a figure in src/data/stats.json`,
	),
];
