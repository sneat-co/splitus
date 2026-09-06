import assert from "node:assert/strict";
import test from "node:test";

import worker, { isReservedPublicPath } from "../worker.js";

const request = (path, method = "GET") =>
  new Request(`https://splitus.app${path}`, { method });
const landing = "<html><body>Split bills with Splitus</body></html>";
const app = "<html><body><splitus-root></splitus-root></body></html>";

function assets({ missingShell = false } = {}) {
  return {
    fetch(input) {
      const path = new URL(input.url).pathname;
      if (path === "/index.app.html") {
        return new Response(null, {
          status: 307,
          headers: { location: "/index.app" },
        });
      }
      if (path === "/index.app") {
        return new Response(missingShell ? "missing shell" : app, {
          status: missingShell ? 404 : 200,
        });
      }
      if (path === "/" || path === "/en/privacy/") {
        return new Response(landing, { status: 200 });
      }
      return new Response("not found", { status: 404 });
    },
  };
}

test("keeps public landing namespaces separate from application routes", () => {
  for (const path of [
    "/",
    "/en/",
    "/en/missing/",
    "/static/app.js",
    "/.well-known/security.txt",
    "/robots.txt",
    "/sitemap-index.xml",
    "/favicon.svg",
    "/manifest.webmanifest",
  ]) {
    assert.equal(isReservedPublicPath(path), true, path);
  }
  assert.equal(isReservedPublicPath("/my"), false);
  assert.equal(isReservedPublicPath("/login"), false);
  assert.equal(
    isReservedPublicPath("/space/group/space-id/bill/bill-id"),
    false,
  );
});

test("serves landing assets and application deep links from distinct shells", async () => {
  const env = { ASSETS: assets() };

  const home = await worker.fetch(request("/"), env);
  assert.equal(home.status, 200);
  assert.match(await home.text(), /Split bills with Splitus/);

  const deepLink = await worker.fetch(
    request("/space/group/space-id/bill/bill-id?from=history"),
    env,
  );
  assert.equal(deepLink.status, 200);
  assert.match(await deepLink.text(), /<splitus-root>/);

  const missingPublicPage = await worker.fetch(request("/en/missing/"), env);
  assert.equal(missingPublicPage.status, 404);
});

test("proxies Firebase Auth helpers before asset and SPA routing", async (t) => {
  const originalFetch = globalThis.fetch;
  let upstream;
  let init;
  globalThis.fetch = async (input, options) => {
    upstream = new URL(input);
    init = options;
    return new Response("firebase handler", {
      status: 307,
      headers: { location: "https://accounts.example.test/continue" },
    });
  };
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const authPost = new Request(
    "https://splitus.app/__/auth/handler?eventId=event",
    {
      method: "POST",
      headers: {
        host: "splitus.app",
        "content-type": "application/x-www-form-urlencoded",
      },
      body: "code=one",
    },
  );
  const response = await worker.fetch(authPost, {
    ASSETS: {
      fetch: () => assert.fail("auth must not reach static assets"),
    },
  });

  assert.equal(
    upstream.href,
    "https://sneat-eur3-1.firebaseapp.com/__/auth/handler?eventId=event",
  );
  assert.equal(init.method, "POST");
  assert.equal(init.headers.get("host"), null);
  assert.equal(init.redirect, "manual");
  assert.equal(await new Response(init.body).text(), "code=one");
  assert.equal(response.status, 307);
  assert.equal(
    response.headers.get("location"),
    "https://accounts.example.test/continue",
  );
});

test("does not disguise a missing application shell as a successful deep link", async () => {
  const response = await worker.fetch(
    request("/space/group/space-id/bill/bill-id"),
    {
      ASSETS: assets({ missingShell: true }),
    },
  );
  assert.equal(response.status, 404);
  assert.equal(await response.text(), "missing shell");
});
