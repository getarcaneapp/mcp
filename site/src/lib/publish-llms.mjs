// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import { copyFileSync, existsSync } from "node:fs";
import { join } from "node:path";

/** The files cmd/gen_llms writes at the root of the repository. */
export const LLMS_FILES = ["llms.txt", "llms-medium.txt", "llms-full.txt"];

/**
 * Copies them into the directory whose files the site serves as they are.
 * @param {string} from the root of the repository
 * @param {string} to
 * @returns {string[]} a problem for each one that is not there
 */
export function publishLlms(from, to) {
	const problems = [];
	for (const name of LLMS_FILES) {
		if (existsSync(join(from, name))) copyFileSync(join(from, name), join(to, name));
		else problems.push(`missing ${name} at the repository root: run go run ./cmd/gen_llms`);
	}
	return problems;
}
