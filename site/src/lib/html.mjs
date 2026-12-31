// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

/**
 * The text of a piece of HTML, with a space for each tag and for a ">" outside
 * one. A "<" that no ">" closes is text. It goes over the text once: a regular
 * expression for a tag reads the rest again from each "<" that nothing closes.
 * @param {string} html
 */
export function withoutTags(html) {
	const parts = html.split(">");
	const last = parts.pop();
	return [...parts.map((part) => part.split("<", 1)[0]), last].join(" ");
}
