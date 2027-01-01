// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Checks the built site (dist/) for what no validator of HTML looks at and
// nobody would see missing in a browser:
//
//   - each page has one <h1>, first in its content, and no heading level is
//     skipped; every link and button has a name, every <nav> a label;
//   - each page has its Markdown twin (index.md beside index.html), links it,
//     and dates it as it dates itself; no twin has lost its page;
//   - no page or twin shows a figure's name (%%actions%%) in its text;
//   - each page allows its inline scripts by hash;
//   - each page has its structured data whole: one graph that parses, whose
//     references find their node, about that page and in its language, with
//     the short nodes of the maintainer, who is the author, and of Arcane's
//     organization, which publishes the page and the site and not the
//     software, and of nobody else; the FAQ's has the page's questions; what a
//     home page offers to be read aloud is on it; the 404 page has none;
//   - the pages say the same of each thing they share: the two home pages
//     write the software, its source code and the site the same, to the byte,
//     and no other page says anything else of them.
//
// The checks are src/lib/built-site.mjs. Run from site/ after a build: pnpm
// run check (CI's site job does, and pages.yml before it publishes).
import { resolve } from "node:path";
import { siteProblems } from "../src/lib/built-site.mjs";
import { report } from "../src/lib/report.mjs";

const { pages, problems } = await siteProblems(resolve("dist"));
report(problems, `built site: ${pages} pages with their outline, names, twins, script policy and structured data in order`);
