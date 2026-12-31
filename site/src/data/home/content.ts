// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// The shape of a landing page, and how its figures are filled in.
//
// The two pages are one object each, en.ts and es.ts, of the one type below;
// src/components/home/Home.astro lays either out. No figure is typed in
// them: a text names the one it needs, {actions} or {tokens.dynamic}, by its
// path in ../stats.json, which cmd/gen_site_stats counts from the code
// (make gen-site-stats). scripts/check-home.mjs, run by every build, fails
// when the two differ in shape or in the figures and pages they name, and
// when either has a number typed in it.
import { figure } from "../../lib/figures.mjs";

/** A figure of the strip or of a panel: its value and what it counts. */
export interface Figure {
	value: string;
	label: string;
	href?: string;
}

/**
 * The text of a page. A `lead`, `note`, `body`, `when` or `more`, an item that
 * is a text and a cell of `ask.rows` may have inline HTML (links, <code>,
 * <strong>). It is written in this repository, never taken from a reader.
 */
export interface HomeContent {
	locale: "en" | "es";
	figures: { label: string; items: Figure[]; note: string };
	what: {
		title: string;
		body: string[];
		forWhom: { title: string; items: string[] };
		isNot: { title: string; items: string[] };
	};
	use: {
		title: string;
		lead: string;
		install: { title: string; note: string; code: string };
		ask: { title: string; note: string; headers: [string, string]; rows: [string, string][] };
	};
	surfaces: {
		title: string;
		lead: string;
		headers: [string, string, string, string];
		rows: { name: string; summary: string; tools: string; tokens: string; when: string }[];
		note: string;
	};
	safety: { title: string; lead: string; kinds: Figure[]; items: string[] };
	checked: { title: string; lead: string; items: { title: string; body: string }[] };
	start: {
		title: string;
		lead: string;
		steps: { title: string; body: string; code?: string; href: string; link: string }[];
		more: string;
	};
}

const placeholder = /\{([a-zA-Z0-9.]+)\}/g;

/** Replaces each {path} of text with that figure, written as locale does. */
export function fill(text: string, locale: HomeContent["locale"]): string {
	return text.replace(placeholder, (_, path: string) => figure(path, locale));
}

/** The whole page with its figures filled in. */
export function filled(content: HomeContent): HomeContent {
	const walk = (node: unknown): unknown => {
		if (typeof node === "string") return fill(node, content.locale);
		if (Array.isArray(node)) return node.map(walk);
		if (node && typeof node === "object") {
			return Object.fromEntries(Object.entries(node).map(([key, value]) => [key, walk(value)]));
		}
		return node;
	};
	return walk(content) as HomeContent;
}
