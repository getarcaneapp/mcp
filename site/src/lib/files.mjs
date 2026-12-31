// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// What the site's code reads in the path of a file, on any system.
import { readdirSync } from "node:fs";
import { sep } from "node:path";

/**
 * Every file and directory under one, by its path from there, with "/".
 * @param {string} directory
 * @param {string} separator what this system writes between two names
 * @returns {string[]}
 */
export const filesUnder = (directory, separator = sep) =>
	readdirSync(directory, { recursive: true }).map((name) => name.replaceAll(separator, "/"));

/**
 * The address of a built page below the site's: "faq/index.html" is "faq/",
 * and a page that is no index, such as the 404, keeps its name.
 * @param {string} name its path in dist/
 */
export const routeOf = (name) => name.replace(/(^|\/)index\.html$/, "$1");

/** Whether the file a remark plugin works on is a page in Spanish. */
export const isSpanish = ({ history }) => /[\\/]docs[\\/]es[\\/]/.test(history?.[0]);
