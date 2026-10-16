// Pins the assets-only routing model: no Worker script, SPA fallback, a single
// `/` -> landing rewrite, and no /__ rule (Firebase Auth's /__/* is served by
// zone routes on the shared sneat-firebase-auth-proxy Worker, not here).
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";

const here = (p) => new URL(`../${p}`, import.meta.url);
const jsonc = (p) =>
  JSON.parse(
    readFileSync(here(p), "utf8")
      .split("\n")
      .filter((l) => !/^\s*\/\//.test(l))
      .join("\n"),
  );

test("wrangler.jsonc is assets-only with an SPA fallback", () => {
  const cfg = jsonc("wrangler.jsonc");
  assert.equal(cfg.main, undefined, "no Worker script: it would bill every request");
  assert.equal(cfg.assets.directory, "./dist");
  assert.equal(cfg.assets.not_found_handling, "single-page-application");
  assert.equal(cfg.assets.run_worker_first, undefined);
  assert.equal(existsSync(here("worker.js")), false);
});

test("_redirects rewrites only `/` to the landing", () => {
  const rules = readFileSync(here("public/_redirects"), "utf8")
    .split("\n")
    .filter((l) => l.trim() && !l.trim().startsWith("#"))
    .map((l) => l.trim().split(/\s+/));
  assert.deepEqual(
    rules.filter(([, , status]) => status === "200"),
    [["/", "/landing", "200"]],
  );
  assert.ok(rules.some(([from, to, s]) => from === "/landing" && to === "/" && s === "301"));
  assert.ok(!rules.some(([from]) => from.startsWith("/__")), "keep /__ out of _redirects");
});

test("assemble-app makes the app index.html the SPA shell", () => {
  const src = readFileSync(here("scripts/assemble-app.mjs"), "utf8");
  assert.match(src, /landing\.html/);
  assert.match(src, /\$\{DIST\}\/index\.html/);
});
