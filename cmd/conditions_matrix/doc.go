// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Command conditions_matrix splits the measurement of conditions (gobco) and
// mutants (gremlins) into parts that run side by side, runs one part, and
// merges what the parts found. It is the logic of
// .github/workflows/conditions.yml, and each step also runs by hand from the
// root of the repository:
//
//	conditions_matrix plan  -packages all -mutants -out plan.json [-github-output <file>]
//	conditions_matrix part  -plan plan.json -id 001 -out parts/001
//	conditions_matrix merge -plan plan.json -parts parts -out conditions.json [-summary <file>] [-gate all]
//
// # plan
//
// -packages is "all" (every package of ./cmd/..., ./internal/... and
// ./test/... with code and tests of its own) or a list of packages or
// patterns such as ./internal/toolutil or ./internal/tools/... Without
// -mutants only the conditions are measured, many packages to a part. With
// it, a large package is split by files and small ones share a part, by
// lines of code; slowSuites lowers the lines a part takes of a package whose
// tests are slow. Generated files (zz_generated_*) are not mutated. The plan
// holds how many mutants each file has, counted in its source, and what no
// part measures with its reason: a package without tests, or a file or the
// tests of a package behind a build tag or for another system, because both
// tools run without build tags.
//
// # part
//
// For each package of the part: scripts/coverage-conditions.sh, then
// scripts/coverage-mutants.sh on the part's files, then
// scripts/coverage-mutants-hand.py on every LIVED, NOT COVERED, ERRORED or
// SKIPPED mutant, and on all of them when gremlins reached no verdict on any,
// so only confirmed survivors are reported as such; a mutant the run by hand
// gave no verdict on is listed apart. The output directory gets each tool's
// raw output and part.json, written again after every step so that a part
// cut short keeps what it had.
//
// A figure is taken only if it adds up: the conditions listed against gobco's
// total, the mutants reported against those the plan counted, and one verdict
// for each mutant run by hand. Anything else is an error of the part, which
// exits 1.
//
// # merge
//
// Joins the parts into one JSON file and one Markdown table. What the plan
// asked for and no part measured is listed as not measured, whatever the
// cause, and the command exits 1. With -gate all it also exits 1 when a
// condition was not evaluated both ways.
//
// Every command exits 2 on a usage error.
package main
