// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

/**
 * Keeps the navigation of a landing page a drawer at every width
 * (src/styles/splash-menu.css). It is a popover, and Starlight takes that
 * attribute away from 50em up, where its sidebar is a fixed column, so here it
 * is put back, now and after each change of width. On another page it does
 * nothing. src/components/Header.astro runs it on every page.
 */
export async function keepMenu(): Promise<void> {
	if (!("hasHero" in document.documentElement.dataset)) return;
	await customElements.whenDefined("sl-sidebar-pane");
	const pane = document.getElementById("starlight__sidebar");
	const restore = () => {
		if (pane?.popover === null) pane.popover = "auto";
	};
	restore();
	// Made after Starlight's own query, so it is told after it too.
	matchMedia("(min-width: 50em)").addEventListener("change", restore);
}
