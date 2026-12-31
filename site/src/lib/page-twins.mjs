// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Holds every English page to a Spanish twin under es/, and the reverse, for
// scripts/check-i18n-parity.mjs.
import { filesUnder } from "./files.mjs";

/** The pages of a list of files, without the extension: twins may differ in it (.md, .mdx). */
const pagesOf = (files) => files.filter((name) => /\.mdx?$/.test(name)).map((name) => name.replace(/\.mdx?$/, ""));

/**
 * @param {string} docs the directory of the pages, src/content/docs
 * @returns {{ pages: number, problems: string[] }} how many pages the English
 *   site has, and each page without its twin
 */
export function pageTwins(docs) {
	const all = pagesOf(filesUnder(docs)).sort((a, b) => a.localeCompare(b));
	const spanish = new Set(all.filter((page) => page.startsWith("es/")).map((page) => page.slice("es/".length)));
	const english = new Set(all.filter((page) => !page.startsWith("es/")));
	return {
		pages: english.size,
		problems: [
			...[...english].filter((page) => !spanish.has(page)).map((page) => `missing Spanish twin: es/${page}`),
			...[...spanish].filter((page) => !english.has(page)).map((page) => `Spanish page without English original: es/${page}`),
		],
	};
}
