// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

// Command audit_site_headers fetches the documentation site and judges the
// security headers its responses carry: Content-Security-Policy with
// frame-ancestors, Strict-Transport-Security, X-Content-Type-Options as
// nosniff, X-Frame-Options, Referrer-Policy and Permissions-Policy, each of
// which must be sent with a value that is not permissive.
//
//	audit_site_headers [-url <page>]... [-attempts n] [-wait d] [-annotate] [-summary <file>]
//
// The site is a GitHub Pages build. GitHub Pages lets a site set none of its
// own response headers, so no file in this repository sets one: they can only
// come from a response header rule in front of a domain of the site's own,
// such as Cloudflare's. At https://getarcaneapp.github.io/mcp/, where the site
// is now, there is no such rule and none of the six is sent, so this command
// fails there. docs.jmrp.io, where the site was before, has one. That is why
// the headers job of .github/workflows/pages.yml, which runs this command
// after a deploy, waits for the repository variable SITE_HEADERS_DOMAIN to
// name a domain with a rule, and why the check reads the live responses rather
// than anything in the tree. The testing page of the site lists what the rule
// must set.
//
// Each header is declared in headers.go with the value to set and a judge of
// what is sent. All six are declared required: the absence of one, or a
// permissive value, fails the run. A header a rule cannot send yet can instead
// be declared pending, with what it waits for. A pending header is reported
// with the value to set and never fails the run; once it is served, the report
// asks for it to be declared required, in headers.go and in the tests that pin
// the declarations, so that losing it fails the check from then on. None is
// declared pending.
//
// What a judge refuses:
//
//   - Strict-Transport-Security without a max-age a browser can read, or with
//     one under a year, the least the HSTS preload list accepts. A browser
//     reads the first such header field and ignores the rest.
//   - X-Content-Type-Options other than nosniff.
//   - X-Frame-Options that refuses no frame, read as the HTML standard reads
//     it: DENY or SAMEORIGIN alone, or several values among which one of
//     deny, sameorigin and allowall appears, refuse; ALLOW-FROM and ALLOWALL
//     alone do not.
//   - Content-Security-Policy that governs no script (neither script-src nor
//     default-src), lets a script load from any host (*, a scheme alone such
//     as https: or data:, or a host that is the wildcard) through script-src,
//     default-src in its absence, or script-src-elem, which a CSP Level 3
//     browser reads for a script element in their place, lets a script
//     evaluate text as code ('unsafe-eval'), lets a plugin load (no
//     object-src or default-src of 'none'), or lets any site frame the page
//     (no frame-ancestors, which default-src does not stand in for, or one
//     that admits any host). Every policy a response carries is enforced, so
//     one that passes is enough. 'unsafe-inline' and 'wasm-unsafe-eval' pass:
//     Starlight writes its theme, sidebar and tab scripts inline, and Pagefind
//     compiles its index from WebAssembly.
//   - Referrer-Policy whose policy, the last token a browser recognizes, sends
//     the full address to other sites (unsafe-url, no-referrer-when-downgrade),
//     or that names no policy a browser knows.
//   - Permissions-Policy that is empty, has a member that is not
//     feature=allowlist, or grants a feature to every origin (feature=*).
//
// With no -url it judges the published site's root and one deep page. A page
// is fetched up to -attempts times, -wait apart, while it fails or answers
// 5xx, since a deploy can still be propagating when the job starts; any other
// answer is final. A page that cannot be fetched, or answers other than 2xx,
// fails the run. -annotate adds a GitHub Actions workflow command for every
// line that is not ok, so a failure, a pending header and a header now served
// each show on the run, and -summary appends the report as a Markdown table
// to the file it names, the job summary in the workflow.
//
// It exits 0 when every required header of every page holds, 1 when one does
// not, a page was not judged or the summary could not be written, and 2 on a
// usage error.
//
// Ported from jmrplens/gitlab-mcp-server's command of the same name (its four
// headers), with frame-ancestors, Referrer-Policy and Permissions-Policy
// added for this site.
package main
