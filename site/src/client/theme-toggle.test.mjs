// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { test } from "node:test";

/** The page the element is on, as far as it looks at it. */
const root = { dataset: {} };
const selects = [{ value: "auto" }, { value: "auto" }];
const stored = new Map();
let blocked = false;
let button;
let ThemeToggle;

Object.assign(globalThis, {
	HTMLElement: class {
		querySelector = (selector) => (selector === "button" ? button : null);
	},
	document: {
		documentElement: root,
		querySelectorAll: (selector) => (selector === "starlight-theme-select select" ? selects : []),
	},
	localStorage: {
		setItem(key, value) {
			if (blocked) throw new Error("storage is blocked");
			stored.set(key, value);
		},
	},
	customElements: {
		define(name, element) {
			assert.equal(name, "am-theme-toggle");
			ThemeToggle = element;
		},
	},
});
await import("./theme-toggle.ts");

/** A new button on the page, and what a click on it does. */
function toggle() {
	let click;
	button = {
		addEventListener(type, listener) {
			assert.equal(type, "click");
			click = listener;
		},
	};
	new ThemeToggle();
	return click;
}

test("each click changes the theme, keeps it and shows it in Starlight's menus", () => {
	const click = toggle();
	root.dataset.theme = "light";
	for (const theme of ["dark", "light"]) {
		click();
		assert.equal(root.dataset.theme, theme);
		assert.equal(stored.get("starlight-theme"), theme);
		assert.deepEqual(selects, [{ value: theme }, { value: theme }]);
	}
});

test("with the storage blocked the theme still changes on the page", (t) => {
	blocked = true;
	t.after(() => {
		blocked = false;
	});
	root.dataset.theme = "dark";
	stored.clear();
	toggle()();
	assert.equal(root.dataset.theme, "light");
	assert.deepEqual([stored.size, selects[1].value], [0, "light"]);
});

test("an element without its button does nothing", () => {
	button = null;
	assert.doesNotThrow(() => new ThemeToggle());
});
