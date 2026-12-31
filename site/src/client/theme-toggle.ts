// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// The button of src/components/ThemeToggle.astro, which says what it does.
class ThemeToggle extends HTMLElement {
	constructor() {
		super();
		this.querySelector("button")?.addEventListener("click", () => {
			const root = document.documentElement;
			const next = root.dataset.theme === "light" ? "dark" : "light";
			root.dataset.theme = next;
			try {
				localStorage.setItem("starlight-theme", next);
			} catch {
				// Storage is blocked: the theme still holds for this page.
			}
			document.querySelectorAll<HTMLSelectElement>("starlight-theme-select select").forEach((select) => {
				select.value = next;
			});
		});
	}
}

customElements.define("am-theme-toggle", ThemeToggle);

// A module, for TypeScript: it exports nothing.
export {};
