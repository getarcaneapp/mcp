// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

/**
 * Ends one of the checks of scripts/: its problems, a line each, and exit
 * status 1; or, with none, what it found in order.
 * @param {string[]} problems
 * @param {string} inOrder
 */
export function report(problems, inOrder) {
	for (const problem of problems) console.error(problem);
	if (problems.length) process.exitCode = 1;
	else console.log(inOrder);
}
