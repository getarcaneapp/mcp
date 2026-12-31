// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Publishes the repository's llms.txt, llms-medium.txt and llms-full.txt at
// the site's root (https://getarcaneapp.github.io/mcp/llms.txt ...), where
// llms.txt links them. cmd/gen_llms generates and checks them at the
// repository root (make check); this copies them into public/ before every
// build, so the published files are never a stale copy (public/llms*.txt is
// not committed). Run from site/ (see package.json).
import { resolve } from "node:path";
import { LLMS_FILES, publishLlms } from "../src/lib/publish-llms.mjs";
import { report } from "../src/lib/report.mjs";

report(publishLlms(resolve(".."), resolve("public")), `published ${LLMS_FILES.join(", ")}`);
