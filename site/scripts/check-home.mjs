// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Fails when the two landing pages (src/data/home/en.ts and es.ts) are not
// twins (src/lib/home-twins.mjs). Nothing else would notice a missing item:
// the build does not check types. It fills every figure in too, so a path that
// stats.json does not have fails here with its name. It also refuses a number
// typed by hand, which can be as wrong in one language as in the other
// (src/lib/typed-figures.mjs).
// Node runs the .ts files itself. Run before every build (see package.json).
import { filled } from "../src/data/home/content.ts";
import { en } from "../src/data/home/en.ts";
import { es } from "../src/data/home/es.ts";
import { homeProblems } from "../src/lib/home-twins.mjs";
import { report } from "../src/lib/report.mjs";

filled(en);
filled(es);
report(homeProblems(en, es), "landing pages: English and Spanish are twins, and no figure is typed");
