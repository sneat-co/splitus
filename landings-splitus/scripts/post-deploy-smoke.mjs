// Post-deploy smoke test for the single splitus.app origin. Asserts both halves
// of the routing model render: the static Astro LANDING at reserved public paths
// and the root-mounted Angular APP shell for application deep links. A broken
// deploy (blank page, 404, wrong half served, dead worker) fails here before
// users see it. See backstage ADR 0001 / the landings-splitus worker.js.
//
// Usage: node scripts/post-deploy-smoke.mjs [baseUrl]
//   baseUrl defaults to https://splitus.app

const base = (process.argv[2] || "https://splitus.app").replace(/\/$/, "");

const failures = [];
const check = (cond, msg) => {
  if (!cond) failures.push(msg);
};

async function get(path, redirect = "follow") {
  const res = await fetch(base + path, { redirect });
  const body = res.status < 400 ? await res.text() : "";
  return { url: res.url, status: res.status, body, res };
}

const isLanding = (b) => /Splitus/.test(b) && /Split bills/.test(b);
const isAppShell = (b) => /<splitus-root>/.test(b);

console.log(`Smoke: ${base}`);

// --- Landing (reserved public paths) ---
const home = await get("/");
check(home.status === 200, `GET / → ${home.status}, want 200`);
check(isLanding(home.body), "/ should serve the Astro landing home");
for (const anchor of [
  'id="how-it-works"',
  'id="split"',
  'id="who"',
  'id="why"',
]) {
  check(home.body.includes(anchor), `/ missing section ${anchor}`);
}

const privacy = await get("/en/privacy/");
check(privacy.status === 200, `GET /en/privacy/ → ${privacy.status}, want 200`);
check(/Privacy/.test(privacy.body), '/en/privacy/ missing "Privacy"');

for (const path of ["/sitemap-index.xml", "/robots.txt", "/favicon.svg"]) {
  const r = await get(path);
  check(r.status === 200, `GET ${path} → ${r.status}, want 200`);
}

// --- Application (root-mounted; served the SPA shell) ---
for (const path of [
  "/login",
  "/my",
  "/start-bill",
  "/start-split",
  "/space/group/space-id/bill/bill-id",
]) {
  const r = await get(path);
  check(r.status === 200, `GET ${path} → ${r.status}, want 200`);
  check(isAppShell(r.body), `${path} should serve the Angular app shell`);
  check(!isLanding(r.body), `${path} must NOT serve the landing`);
}

if (failures.length) {
  console.error(`\n❌ SMOKE FAILED (${failures.length}):`);
  failures.forEach((f) => console.error("   - " + f));
  process.exit(1);
}
console.log("✅ SMOKE PASSED: landing + app routing serve as expected.");
