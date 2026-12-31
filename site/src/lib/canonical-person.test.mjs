// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

import assert from "node:assert/strict";
import { createServer } from "node:http";
import { syncBuiltinESMExports } from "node:module";
import { test } from "node:test";
import timers from "node:timers/promises";

import { canonicalPerson, fetchPerson, PERSON_ID, personNode } from "./canonical-person.mjs";

const person = { "@type": "Person", "@id": PERSON_ID };
const answer = (status, body = "") => (response) => response.writeHead(status).end(body);
const ok = answer(200, JSON.stringify(person));

/** A server that gives its nth request the nth answer, and the last one from then on. */
async function serve(t, ...answers) {
	const seen = { requests: 0, warnings: [] };
	const server = createServer((_request, response) => {
		answers[Math.min(seen.requests++, answers.length - 1)](response);
	});
	await new Promise((listening) => server.listen(0, "127.0.0.1", listening));
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	const url = `http://127.0.0.1:${server.address().port}/person.jsonld`;
	seen.read = (timeoutMs = 10_000) =>
		fetchPerson(url, { pausesMs: [1, 1, 1], timeoutMs, warn: (message) => seen.warnings.push(message) });
	return seen;
}

for (const [name, first, timeoutMs] of [
	["a 503", answer(503)],
	["a 429", answer(429)],
	["a dropped connection", (response) => response.destroy()],
	[
		"a body cut short",
		(response) => {
			response.writeHead(200, { "content-length": 1000 });
			response.write("{", () => response.destroy());
		},
	],
	["no answer in time", () => {}, 1_000],
]) {
	test(`the document is asked for again after ${name}`, async (t) => {
		const seen = await serve(t, first, ok);
		assert.deepEqual(await seen.read(timeoutMs), person);
		assert.equal(seen.requests, 2);
		assert.equal(seen.warnings.length, 1);
	});
}

test("a host that keeps failing stops the build, with its last answer", async (t) => {
	const seen = await serve(t, answer(500), answer(503));
	await assert.rejects(seen.read(), (error) => {
		assert.match(error.message, /identity file, http:\S+: HTTP 503 \(attempt 4\)\. The site is not built/);
		// Either word makes Astro end the output with a hint about browser code.
		assert.doesNotMatch(error.message, /document|window/);
		return true;
	});
	assert.equal(seen.requests, 4);
});

for (const [name, only, message] of [
	["a 404", answer(404), /HTTP 404 \(attempt 1\)/],
	["a page that is not JSON", answer(200, "<html>"), /JSON.* \(attempt 1\)/],
	["JSON that is no object", answer(200, "null"), /it is not the Person \S+ \(@type undefined/],
	["a node of another type", answer(200, JSON.stringify({ ...person, "@type": "Thing" })), /\(@type "Thing", @id "\S+#person"\)/],
	["a Person without an identifier", answer(200, '{"@type":"Person"}'), /\(@type "Person", @id undefined\)/],
	[
		"somebody else's Person",
		answer(200, '{"@type":"Person","@id":"https://example.org/#me"}'),
		/not the Person https:\/\/jmrp\.io\/#person \(@type "Person", @id "https:\/\/example\.org\/#me"\)/,
	],
]) {
	test(`${name} is final`, async (t) => {
		const seen = await serve(t, only, ok);
		await assert.rejects(seen.read(), message);
		assert.equal(seen.requests, 1);
	});
}

test("the node keeps the document's topics first and adds the ones it lacks", () => {
	const docker = { "@type": "Thing", name: "Docker engine", "@id": "http://www.wikidata.org/entity/Q15206305" };
	const node = personNode({ "@context": "https://schema.org", ...person, email: "a@example.org", knowsAbout: [docker, "go"] });
	assert.equal(node["@context"], undefined);
	assert.equal(node.email, "a@example.org");
	assert.deepEqual(node.knowsAbout.slice(0, 2), [docker, "go"]);
	const names = node.knowsAbout.slice(2).map(({ name }) => name);
	assert.ok(names.includes("Model Context Protocol"));
	assert.ok(!names.includes("Docker") && !names.includes("Go"));
	// A topic can have only one of the two.
	const partial = personNode({ ...person, knowsAbout: [{ "@id": "http://www.wikidata.org/entity/Q37227" }, { name: "PODMAN" }] });
	assert.deepEqual(
		partial.knowsAbout.slice(2).map(({ name }) => name),
		["Model Context Protocol", "Docker", "Docker Compose", "containerization", "self-hosting"],
	);
});

test("a document without topics gets this project's", () => {
	assert.deepEqual(
		personNode(person).knowsAbout,
		[
			["Model Context Protocol", "Q133436854"],
			["Docker", "Q15206305"],
			["Go", "Q37227"],
			["Docker Compose", "Q66317867"],
			["Podman", "Q70876440"],
			["containerization", "Q2079320"],
			["self-hosting", "Q65090673"],
		].map(([name, id]) => ({ "@type": "Thing", name, "@id": `http://www.wikidata.org/entity/${id}` })),
	);
});

test("a build reads the document once and gives it to the pages as a module", async (t) => {
	const asked = [];
	t.mock.method(globalThis, "fetch", async (url) => {
		asked.push(url);
		return asked.length === 1 ? new Response("", { status: 503 }) : new Response(JSON.stringify(person));
	});
	// The pause before the second attempt.
	t.mock.method(timers, "setTimeout", async () => {});
	syncBuiltinESMExports();
	const said = [];
	const logger = { warn: (message) => said.push(message), info: (message) => said.push(message) };
	const configs = [];
	const { name, hooks } = canonicalPerson();
	assert.equal(name, "canonical-person");
	const setup = hooks["astro:config:setup"];
	const updateConfig = (config) => configs.push(config);

	await setup({ command: "preview", updateConfig, logger });
	assert.deepEqual([asked, configs], [[], []]);

	await setup({ command: "build", updateConfig, logger });
	assert.equal(asked.length, 2);
	assert.match(asked[0], /\/person\.jsonld$/);
	assert.deepEqual(said, ["attempt 1: HTTP 503; trying again in 2000 ms", `read ${PERSON_ID}`]);
	const [plugin] = configs[0].vite.plugins;
	const id = plugin.resolveId("virtual:canonical-person");
	assert.equal(plugin.load(id), `export default ${JSON.stringify(personNode(person))};`);
	assert.deepEqual([plugin.resolveId("astro"), plugin.load("astro")], [undefined, undefined]);
});

test("a refusal without a body is told as such", async (t) => {
	t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 404 }));
	await assert.rejects(fetchPerson("https://x/"), /: HTTP 404 \(attempt 1\)/);
});

test("a refusal is told as such although its body cannot be closed", async (t) => {
	const body = new ReadableStream({
		cancel() {
			throw new Error("already gone");
		},
	});
	t.mock.method(globalThis, "fetch", async () => new Response(body, { status: 404 }));
	await assert.rejects(fetchPerson("https://x/"), /HTTP 404 \(attempt 1\)/);
});

test("the reason of a failed request is in the error, when it has one", async (t) => {
	const failure = async (error) => {
		t.mock.method(globalThis, "fetch", async () => {
			throw error;
		});
		const warned = [];
		await assert.rejects(fetchPerson("https://x/", { pausesMs: [], warn: (message) => warned.push(message) }), (thrown) => {
			assert.equal(thrown.cause.cause, error);
			warned.push(thrown.message);
			return true;
		});
		return warned.join("\n");
	};
	assert.match(await failure(new TypeError("fetch failed", { cause: { code: "ENOTFOUND" } })), /: fetch failed \(ENOTFOUND\) \(attempt 1\)/);
	assert.match(await failure(new TypeError("fetch failed", { cause: new Error("bad port") })), /: fetch failed \(bad port\) \(attempt 1\)/);
	assert.match(await failure(new Error("timed out")), /: timed out \(attempt 1\)/);
});
