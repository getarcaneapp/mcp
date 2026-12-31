// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// The Markdown twin of a page: the same words without the navigation, for a
// reader that wants the text (an assistant, curl). It is served at the page's
// own path with index.md at the end, and the page's head links it.
//
// A plain Markdown page is its own source with the figures written in and the
// links made absolute. An .mdx page also loses its imports, and each component
// becomes the Markdown nearest to it. A component this file does not know
// stops the build, so a page cannot lose a part of itself here in silence.
import { fillMarkdown } from "./figures.mjs";
import { lines, outsideCode, withoutCode, withoutComments } from "./markdown.mjs";

const ORIGIN = "https://docs.jmrp.io";

// Starlight's titles for an aside that names none.
const ASIDES = {
	en: { note: "Note", tip: "Tip", caution: "Caution", danger: "Danger" },
	es: { note: "Nota", tip: "Consejo", caution: "Precaución", danger: "Peligro" },
};

const TAG = /^<(\/?)([A-Z]\w*)((?:\s[^>]*)?)>$/;
const DIRECTIVE = /^\s*:::(?:(note|tip|caution|danger)(?:\[(.*)\])?)?\s*$/;

const attribute = (attrs, name) => new RegExp(String.raw`\s${name}="([^"]*)"`).exec(attrs)?.[1];
const withoutTab = (line) => line.replace(/^\t/, "");

/** The twin being written, a line at a time. */
class Twin {
	#lines = [];
	#quoted = false;
	#titles;

	constructor(locale) {
		this.#titles = ASIDES[locale];
	}

	/** A line of text. Blank ones left side by side by what was dropped are one. */
	push(line) {
		if (this.#quoted) this.#lines.push(`> ${withoutTab(line)}`.trimEnd());
		else if (line.trim()) this.#lines.push(line);
		else if (this.#lines.at(-1) !== "") this.#lines.push("");
	}

	/**
	 * A line of a code block. In a quote it only gets the prefix, because its
	 * spaces are content; tabbed says that its first tab is the page's.
	 */
	pushCode(line, tabbed) {
		if (!this.#quoted) this.#lines.push(line);
		else if (line) this.#lines.push(`> ${tabbed ? withoutTab(line) : line}`);
		else this.#lines.push(">");
	}

	/** Opens an aside: a quote whose first line is its title. */
	quote(type, title = this.#titles[type]) {
		this.push(`> **${title}**`);
		this.#quoted = true;
		this.push("");
	}

	unquote() {
		this.#quoted = false;
	}

	/** Not trim(): the first line's indent may be that of a code block. push() leaves one blank line there at most. */
	toString() {
		return this.#lines.join("\n").replace(/^\n/, "").trimEnd();
	}
}

const layout = () => undefined;

/** What each component becomes, at its start tag and at its end tag (close). */
const COMPONENTS = new Map([
	// These only lay out what is inside them.
	["Steps", layout],
	["Tabs", layout],
	[
		"Aside",
		(out, close, attrs) => {
			if (close) out.unquote();
			else out.quote(attribute(attrs, "type") ?? "note", attribute(attrs, "title"));
		},
	],
	[
		"TabItem",
		(out, close, attrs) => {
			if (!close) out.push(`**${attribute(attrs, "label")}**`);
		},
	],
]);

/** Whether the line is an aside's directive, written out as a quote. */
function directive(line, out) {
	const [found, type, title] = DIRECTIVE.exec(line) ?? [];
	if (found === undefined) return false;
	if (type) out.quote(type, title);
	else out.unquote();
	return true;
}

/** Whether the line is an import or a component's tag of its own, written out as what it becomes. */
function component(line, out) {
	if (/^import\s.*\sfrom\s/.test(line)) return true;
	const tag = TAG.exec(line.trim());
	const become = COMPONENTS.get(tag?.[2]);
	become?.(out, Boolean(tag[1]), tag[3]);
	return become !== undefined;
}

/**
 * The body of a page as plain Markdown: components, directives, imports,
 * comments and runs of blank lines reduced. Code is left as written.
 * @param {string} source
 * @param {{ locale: "en" | "es", mdx: boolean, name: string }} page
 */
export function reduce(source, { locale, mdx, name }) {
	const out = new Twin(locale);
	// Whether the code block being read is indented by a tab, as an .mdx page
	// writes what is inside a component; null outside a block.
	let tabbed = null;
	for (const { line, code, text } of lines(mdx ? source : withoutComments(source), mdx)) {
		if (code) {
			tabbed ??= mdx && line.startsWith("\t");
			out.pushCode(line, tabbed);
			continue;
		}
		tabbed = null;
		if (directive(line, out) || (mdx && component(line, out))) continue;
		const unknown = mdx && /<\/?[A-Z]\w*/.exec(text);
		if (unknown) throw new Error(`${name}: src/lib/twin.mjs has no Markdown for ${unknown[0]}`);
		out.push(line);
	}
	return out.toString();
}

/** Markdown with the site's own links, Markdown or HTML, made absolute. */
const absolute = (markdown) =>
	outsideCode(markdown, (text) =>
		text
			.replaceAll("](/arcane-mcp/", `](${ORIGIN}/arcane-mcp/`)
			.replaceAll('href="/arcane-mcp/', `href="${ORIGIN}/arcane-mcp/`)
			// A link's definition, "[a]: /arcane-mcp/b/", on a line of its own.
			.replace(/^([ \t]*\[[^[\]\n]+\]:[ \t]*)\/arcane-mcp\//gm, `$1${ORIGIN}/arcane-mcp/`),
	);

/** The HTML the landing pages' text uses, as Markdown. */
export function inline(html) {
	const text = html
		.replace(/<code>(.*?)<\/code>/g, "`$1`")
		.replace(/<strong>(.*?)<\/strong>/g, "**$1**")
		.replace(/<a href="([^"]*)">(.*?)<\/a>/g, "[$2]($1)");
	if (withoutCode(text).includes("<")) throw new Error(`src/lib/twin.mjs has no Markdown for the HTML in: ${html}`);
	return text;
}

const list = (items) => items.map((item) => `- ${inline(item)}`).join("\n");
const table = (headers, rows) =>
	[headers, headers.map(() => "---"), ...rows].map((row) => `| ${row.join(" | ")} |`).join("\n");
const fence = (code) => `\`\`\`bash\n${code}\n\`\`\``;

/**
 * A landing page as Markdown, in the order Home.astro lays it out.
 * @param {import("../data/home/content.ts").HomeContent} home filled in
 */
export function homeMarkdown({ figures, what, use, surfaces, safety, checked, start }) {
	const linked = (label, href) => (href ? `[${label}](${href})` : label);
	const counts = (items) => items.map(({ value, label, href }) => `- ${value} ${linked(label, href)}`).join("\n");
	return [
		`## ${figures.label}`,
		counts(figures.items),
		inline(figures.note),
		`## ${what.title}`,
		...what.body.map(inline),
		`### ${what.forWhom.title}`,
		list(what.forWhom.items),
		`### ${what.isNot.title}`,
		list(what.isNot.items),
		`## ${use.title}`,
		inline(use.lead),
		`### ${use.install.title}`,
		inline(use.install.note),
		fence(use.install.code),
		`### ${use.ask.title}`,
		inline(use.ask.note),
		table(use.ask.headers, use.ask.rows.map((row) => row.map(inline))),
		`## ${surfaces.title}`,
		inline(surfaces.lead),
		table(
			surfaces.headers,
			surfaces.rows.map((row) => [`\`${row.name}\`: ${row.summary}`, row.tools, row.tokens, inline(row.when)]),
		),
		inline(surfaces.note),
		`## ${safety.title}`,
		inline(safety.lead),
		counts(safety.kinds),
		list(safety.items),
		`## ${checked.title}`,
		inline(checked.lead),
		...checked.items.flatMap(({ title, body }) => [`### ${title}`, inline(body)]),
		`## ${start.title}`,
		inline(start.lead),
		...start.steps.flatMap((step) => [
			`### ${step.title}`,
			inline(step.body),
			...(step.code ? [fence(step.code)] : []),
			`[${step.link}](${step.href})`,
		]),
		inline(start.more),
	].join("\n\n");
}

/**
 * The whole twin. The date of the page goes under Source after the build
 * (after-build.mjs), read from the page itself.
 * @param {{ title: string, description: string, route: string, body: string, locale: string }} page
 *   route is the page's path below the base: "", "es/", "faq/"
 */
export const twin = ({ title, description, route, body, locale }) =>
	`# ${title}\n\n${fillMarkdown(description, locale)}\n\nSource: ${ORIGIN}/arcane-mcp/${route}\n\n---\n\n${absolute(fillMarkdown(body, locale))}\n`;
