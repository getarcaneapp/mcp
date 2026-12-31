// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { filesUnder, isSpanish, routeOf } from "./files.mjs";

test("a file is named by its path from the directory, with the same bar on any system", (t) => {
	const root = mkdtempSync(join(tmpdir(), "files-"));
	t.after(() => rmSync(root, { recursive: true }));
	mkdirSync(join(root, "a/b"), { recursive: true });
	writeFileSync(join(root, "a/b/c.md"), "");
	assert.deepEqual(new Set(filesUnder(root)), new Set(["a", "a/b", "a/b/c.md"]));
	// What stands between two names is what the system says it is.
	assert.deepEqual(new Set(filesUnder(join(root, "a"), ".")), new Set(["b", "b/c/md"]));
});

test("a page is at the path of its index", () => {
	for (const [name, route] of [
		["index.html", ""],
		["es/index.html", "es/"],
		["reference/tools/index.html", "reference/tools/"],
		["404.html", "404.html"],
		["old-index.html", "old-index.html"],
		["index.html/404.html", "index.html/404.html"],
	]) {
		assert.equal(routeOf(name), route);
	}
});

test("a page is in Spanish when it is in docs/es", () => {
	const spanish = (...history) => isSpanish({ history });
	assert.ok(spanish("/site/src/content/docs/es/faq.md"));
	assert.ok(spanish(String.raw`C:\site\src\content\docs\es\faq.md`));
	assert.ok(!spanish("/site/src/content/docs/faq.md"));
	assert.ok(!spanish("/site/src/content/docs/essay/faq.md"));
	assert.ok(!spanish("/site/es/docs/faq.md"));
	assert.ok(!spanish());
	assert.ok(!isSpanish({}));
});
