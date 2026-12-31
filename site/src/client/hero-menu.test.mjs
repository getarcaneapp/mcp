// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { test } from "node:test";

import { keepMenu } from "./hero-menu.ts";

/** Runs it on a page: what it finds there is what a browser would give it. */
async function run(t, { dataset, pane }) {
	const page = { asked: [], defined: [], change: undefined };
	const globals = {
		document: {
			documentElement: { dataset },
			getElementById: (id) => {
				page.asked.push(id);
				return pane;
			},
		},
		customElements: { whenDefined: async (name) => page.defined.push(name) },
		matchMedia: (query) => ({
			addEventListener: (type, listener) => {
				page.change = { query, type, listener };
			},
		}),
	};
	Object.assign(globalThis, globals);
	t.after(() => {
		for (const name of Object.keys(globals)) delete globalThis[name];
	});
	await keepMenu();
	return page;
}

test("the landing page's drawer stays a popover at every width", async (t) => {
	const pane = { popover: null };
	const { asked, defined, change } = await run(t, { dataset: { hasHero: "" }, pane });
	assert.deepEqual([asked, defined], [["starlight__sidebar"], ["sl-sidebar-pane"]]);
	assert.equal(pane.popover, "auto");
	assert.deepEqual([change.query, change.type], ["(min-width: 50em)", "change"]);
	pane.popover = null;
	change.listener();
	assert.equal(pane.popover, "auto");
	pane.popover = "manual";
	change.listener();
	assert.equal(pane.popover, "manual");
});

test("a landing page without a sidebar is left alone", async (t) => {
	const { change } = await run(t, { dataset: { hasHero: "" }, pane: null });
	assert.doesNotThrow(change.listener);
});

test("on another page the script does nothing", async (t) => {
	const { asked, change } = await run(t, { dataset: {}, pane: { popover: null } });
	assert.deepEqual([asked, change], [[], undefined]);
});
