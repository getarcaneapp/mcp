// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { classify, rehypeWideTables } from "./wide-tables.mjs";

const prose = "x ".repeat(40).trim();

test("a table of records stacks, a table of short cells does not", () => {
	assert.equal(classify([["Field", "Required", "Notes"], ["a", "yes", prose]]), "narrow");
	assert.equal(classify([["Field", "Required", "Notes"], ["a", "yes", "short"]]), "");
	// Two columns of prose have room to wrap; the first cell is the heading.
	assert.equal(classify([["Field", "Notes"], ["a", prose]]), "");
	assert.equal(classify([["Field", "A", "B"], [prose, "a", "b"]]), "");
	assert.equal(classify([["Only"], ["x".repeat(40)]]), "");
	// From sixty characters a cell is prose; the heading of its column is not counted.
	const notes = (text, heading = "Notes") => classify([["Field", "Required", heading], ["a", "yes", text]]);
	assert.equal(notes("x ".repeat(30)), "narrow");
	assert.equal(notes("x ".repeat(29)), "");
	assert.equal(notes("short", prose), "");
});

test("a word too long for a phone is reason enough", () => {
	assert.equal(classify([["Resource", "What"], ["x".repeat(22), "b"]]), "narrow");
	assert.equal(classify([["Resource", "What"], ["x".repeat(21), "b"]]), "");
	assert.equal(classify([["Resource", "What"], [`${"x".repeat(22)} b`, "c"]]), "narrow");
});

test("a table wider than the column stacks at every width", () => {
	// 720 px less one gap of 24 is 92.8 characters, 24 of them for the prose.
	assert.equal(classify([["A", "B"], ["x".repeat(68), prose]]), "narrow");
	assert.equal(classify([["A", "B"], ["x".repeat(69), prose]]), "always");
	// Six columns have five gaps: 80 characters are the 600 px that are left.
	const six = (last) => classify([Array(6).fill("A"), [22, 12, 12, 12, 12, last].map((length) => "x".repeat(length))]);
	assert.deepEqual([six(10), six(11)], ["narrow", "always"]);
	// A cell that is not there takes no more than its heading.
	assert.equal(classify([["A", "B"], ["x".repeat(90)]]), "narrow");
});

test("the table of domains keeps its columns on a desktop in both languages", () => {
	for (const locale of ["", "es/"]) {
		const page = new URL(`../content/docs/${locale}reference/tools/index.md`, import.meta.url);
		const text = readFileSync(page, "utf8").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/[`*]/g, "");
		const rows = [...text.matchAll(/^\| (.+) \|$/gm)].map(([, row]) => row.split(" | "));
		assert.ok(rows.length > 50, `${locale}: ${rows.length} rows`);
		// The second row is the one of dashes.
		assert.equal(classify(rows.toSpliced(1, 1)), "narrow", `${locale}reference/tools/`);
	}
});

const element = (tagName, ...children) => ({ type: "element", tagName, properties: {}, children });
const cells = (tag, ...texts) => element("tr", ...texts.map((value) => element(tag, { type: "text", value })));
const tableOf = (...rows) =>
	element("table", element("thead", cells("th", "Name", "Kind", "Notes")), element("tbody", ...rows));

test("the plugin wraps the table, labels its cells and restates its roles", () => {
	const line = { type: "text", value: "\n" };
	const row = cells("td", "a", "read", prose);
	const head = element("thead", cells("th", " Name ", "Kind", "Notes"));
	const body = element("tbody", line, row, line);
	head.children[0].children[2].children = [element("code", { type: "text", value: "the" }), { type: "text", value: " notes" }];
	row.children.unshift(line);
	const table = element("table", line, head, line, body);
	const tree = { type: "root", children: [line, element("section", table)] };
	rehypeWideTables()(tree);
	const [wrapper] = tree.children[1].children;
	assert.deepEqual(wrapper, { type: "element", tagName: "div", properties: { className: ["stacks"] }, children: [table] });
	assert.equal(wrapper.children[0], table);
	assert.equal(table.properties.role, "table");
	assert.equal(body.properties.role, "rowgroup");
	assert.deepEqual(head.children[0].children[1].properties, { role: "columnheader", scope: "col" });
	assert.equal(row.properties.role, "row");
	assert.deepEqual(
		row.children.slice(1).map((cell) => cell.properties),
		["Name", "Kind", "the notes"].map((dataLabel) => ({ role: "cell", dataLabel })),
	);
	assert.deepEqual(line, { type: "text", value: "\n" });
});

test("a table wider than the usual column is marked for every width", () => {
	const wide = "https://example.com/".padEnd(60, "x");
	const tree = { type: "root", children: [tableOf(cells("td", wide, wide, wide))] };
	rehypeWideTables()(tree);
	assert.deepEqual(tree.children[0].properties.className, ["stacks", "stacks-always"]);
});

test("the plugin leaves other tables as they are", () => {
	const headings = element("table", element("thead", cells("th", "x".repeat(30), "Kind")));
	for (const table of [tableOf(cells("td", "a", "read", "b")), tableOf(), headings]) {
		const tree = { type: "root", children: [table] };
		rehypeWideTables()(tree);
		assert.equal(tree.children[0], table);
		assert.deepEqual(table.properties, {});
	}
});
