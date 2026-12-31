// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Fails when an English page has no Spanish twin under es/, or the reverse.
// Run from site/ before every build (see package.json).
import { resolve } from "node:path";
import { pageTwins } from "../src/lib/page-twins.mjs";
import { report } from "../src/lib/report.mjs";

const { pages, problems } = pageTwins(resolve("src/content/docs"));
report(problems, `i18n parity: ${pages} pages, each with its Spanish twin`);
