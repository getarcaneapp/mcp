// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Pages under es/ spell /arcane-mcp/es/... themselves (test/sitelinks checks
// it); this remark plugin is a safety net that rewrites any /arcane-mcp/path/
// link left in a Spanish page to /arcane-mcp/es/path/ at build time.
import { isSpanish } from "./files.mjs";

const COMPONENTS = new Set(["mdxJsxFlowElement", "mdxJsxTextElement"]);

/**
 * @param {string} base the site's path, without the last slash: "/arcane-mcp"
 */
export function remarkLocaleLinks(base) {
	const prefix = `${base}/`;
	const spanish = `${base}/es/`;
	const localised = (url) =>
		typeof url === "string" && url.startsWith(prefix) && !url.startsWith(spanish) ? url.replace(prefix, spanish) : url;
	function visit(node) {
		if (node.type === "link" || node.type === "definition") node.url = localised(node.url);
		if (COMPONENTS.has(node.type)) {
			for (const attribute of node.attributes) {
				if (attribute.name === "href" || attribute.name === "link") attribute.value = localised(attribute.value);
			}
		}
		node.children?.forEach(visit);
	}
	return (tree, file) => {
		if (isSpanish(file)) visit(tree);
	};
}
