import test from "node:test";
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import worker from "./worker.js";

const origin = "https://artwork.example";
const path = "/v1/tv/12345678";
const ip = "192.0.2.42";
const empty = { backdrops: [], logos: [] };
const day = 86400000;

function fixture(t) {
  const entries = new Map();
  const logs = [], calls = [], clients = [], misses = [];
  const token = randomUUID();
  const env = {
    TMDB_TOKEN: token,
    RATE_LIMITER: { async limit({ key }) { clients.push(key); return { success: true }; } },
    UPSTREAM_LIMITER: { async limit({ key }) { misses.push(key); return { success: true }; } },
  };
  const state = { env, logs, calls, clients, misses, entries, reply: () => Response.json(empty) };
  const original = Object.getOwnPropertyDescriptor(globalThis, "caches");
  globalThis.caches = { default: {
    async match(key) {
      const entry = entries.get(key);
      if (entry && entry.expires <= Date.now()) entries.delete(key);
      return entries.get(key)?.response.clone();
    },
    async put(key, response) {
      const ttl = Number(response.headers.get("Cache-Control").split("=")[1]);
      entries.set(key, { response, expires: Date.now() + ttl * 1000 });
    },
  } };
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "caches", original);
    else delete globalThis.caches;
  });
  t.mock.method(console, "log", (...args) => logs.push(args.join(" ")));
  t.mock.method(globalThis, "fetch", async (url, options) => {
    calls.push({ url, ...options });
    return state.reply(options);
  });
  state.get = async (route = path, method = "GET", status = 200) => {
    const response = await worker.fetch(new Request(origin + route, {
      method, headers: { "CF-Connecting-IP": ip, Authorization: "ignored" },
    }), env);
    const text = await response.text();
    const headers = response.headers;
    const output = JSON.stringify([text, [...headers], logs, calls.map(c => c.url), [...entries.keys()]]);
    for (const secret of [token, env.TMDB_TOKEN]) {
      if (secret) assert.ok(!output.includes(secret), "credential leaked");
    }
    for (const line of logs) {
      if (line === "credential_rejected") continue;
      const event = JSON.parse(line);
      assert.deepEqual(Object.keys(event).sort(), ["cached", "duration", "event", "status"]);
      assert.equal(event.event, "request");
      assert.equal(typeof event.cached, "boolean");
      assert.ok(Number.isFinite(event.duration));
      assert.ok(Number.isInteger(event.status));
    }
    assert.equal(JSON.parse(logs.at(-1)).status, status);
    assert.equal(response.status, status);
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.equal(headers.get("X-Stored-At"), null);
    if (status >= 500 || status === 429) assert.equal(headers.get("Cache-Control"), "no-store");
    if (method === "HEAD") {
      assert.equal(text, "");
      return { headers };
    }
    const body = JSON.parse(text);
    assert.equal(body.schemaVersion, 1);
    if (status >= 400) {
      const errors = { 400: "bad_request", 404: "not_found", 405: "bad_request", 429: "rate_limited" };
      assert.deepEqual(body, { schemaVersion: 1, error: errors[status] ?? "unavailable" });
    }
    return { body, headers };
  };
  return state;
}

test("only canonical routes and methods reach TMDB", async t => {
  const f = fixture(t);
  for (const id of ["0", "01", "-1", "+1", "1.0", "1e2", "100000000", "%31", "1%2F2"]) {
    await f.get("/v1/tv/" + id, "GET", 404);
  }
  for (const route of ["/", path + "/", "/v1/movie/1/season/0", ...["201", "00", "-1", "2/foo"].map(n => path + "/season/" + n)]) {
    await f.get(route, "GET", 404);
  }
  for (const query of ["?", "?api_key=x", "?a=b"]) await f.get(path + query, "GET", 400);
  for (const method of ["POST", "DELETE", "OPTIONS"]) {
    assert.equal((await f.get(path, method, 405)).headers.get("Allow"), "GET, HEAD");
  }
  assert.equal(f.calls.length, 0);
});

test("images are ranked, filtered, capped and projected", async t => {
  const f = fixture(t);
  const picture = (path, lang, avg, count = 1) => ({
    file_path: path, width: 10, height: 5, iso_639_1: lang, vote_average: avg, vote_count: count,
    extra: f.env.TMDB_TOKEN,
  });
  const neutral = Array.from({ length: 7 }, (_, i) => picture("/" + i + ".jpg", null, i));
  const bad = ["/foo.svg", "/x.jpg?a", "//a.jpg", "/../x.png", "/x.JPG", ["/x.jpg"]]
    .map(p => picture(p, null, 10));
  bad.push(picture("/en.jpg", "en", 10), { ...neutral[0], width: -1, vote_average: 10 },
    { ...neutral[0], height: "4", vote_average: 10 }, null);
  const pictures = [...bad, ...neutral, picture("/A-b_1.webp", null, 5, 8),
    picture("/b.jpeg", "ja", 1), picture("/a.png", "ja", 2)];
  f.reply = () => Response.json({ backdrops: pictures, logos: pictures, id: 2 });
  const { body } = await f.get();
  const expected = (path, language = null) => ({ path, width: 10, height: 5, language });
  const backdrops = ["/6.jpg", "/A-b_1.webp", "/5.jpg", "/4.jpg", "/3.jpg"].map(p => expected(p));
  assert.deepEqual(body, { schemaVersion: 1, backdrops,
    logos: [expected("/a.png", "ja"), expected("/b.jpeg", "ja"), ...backdrops.slice(0, 4)] });
  await f.get("/v1/movie/99999999");
  assert.deepEqual(f.calls.map(c => c.url), ["tv/12345678", "movie/99999999"].map(p =>
    "https://api.themoviedb.org/3/" + p + "/images?include_image_language=ja,null"));
  assert.deepEqual(f.calls[0].headers, { Authorization: "Bearer " + f.env.TMDB_TOKEN });
});

test("season boundaries, calendar dates and still paths", async t => {
  const f = fixture(t);
  f.reply = () => Response.json({ episodes: [
    { episode_number: 1, air_date: "2026-07-04", still_path: "/x.jpg", name: f.env.TMDB_TOKEN },
    { episode_number: 2, air_date: "2026-02-29", still_path: "/a/b.jpg" },
    { episode_number: 3, air_date: null, still_path: null }, { episode_number: "4" }, null,
  ] });
  for (const n of [0, 200]) {
    const { body } = await f.get("/v1/tv/1/season/" + n);
    assert.equal(f.calls.at(-1).url, "https://api.themoviedb.org/3/tv/1/season/" + n + "?language=ja-JP");
    assert.deepEqual(body, { schemaVersion: 1, episodes: [
      { number: 1, airDate: "2026-07-04", still: "/x.jpg" },
      { number: 2, airDate: null, still: null }, { number: 3, airDate: null, still: null },
    ] });
  }
});

test("HEAD and GET share one in-flight read and cache key, limits count separately", async t => {
  const f = fixture(t);
  const ready = Promise.withResolvers();
  const release = Promise.withResolvers();
  f.reply = () => { ready.resolve(); return release.promise; };
  const head = f.get(path, "HEAD");
  await ready.promise;
  const get = f.get();
  release.resolve(Response.json(empty));
  const [a, b] = await Promise.all([head, get]);
  assert.deepEqual([...a.headers], [...b.headers]);
  assert.deepEqual(b.body, { schemaVersion: 1, ...empty });
  assert.equal(f.calls.length, 1);
  assert.equal(f.calls[0].method ?? "GET", "GET");
  assert.equal(f.logs.filter(line => !JSON.parse(line).cached).length, 2);
  await f.get();
  assert.deepEqual(f.clients, [ip, ip, ip]);
  assert.deepEqual(f.misses, ["global"]);
  assert.deepEqual([...f.entries.keys()], [origin + path]);
  assert.equal(JSON.parse(f.logs.at(-1)).cached, true);
});

test("seven days fresh, stale on refresh failure, no extension beyond day thirty", async t => {
  t.mock.timers.enable({ apis: ["Date"], now: 1000 });
  const f = fixture(t);
  const first = await f.get();
  assert.equal(first.headers.get("Cache-Control"), "public, max-age=604800");
  f.reply = () => new Response(null, { status: 500 });
  t.mock.timers.tick(7 * day - 1000);
  assert.equal((await f.get()).headers.get("Cache-Control"), "public, max-age=1");
  assert.equal(f.calls.length, 1);
  t.mock.timers.tick(1000);
  const stale = await f.get();
  assert.deepEqual(stale.body, first.body);
  assert.equal(stale.headers.get("X-Artwork-Stale"), "1");
  assert.equal(stale.headers.get("Cache-Control"), "no-store");
  assert.equal(JSON.parse(f.logs.at(-1)).cached, true);
  t.mock.timers.tick(23 * day - 1);
  await f.get();
  t.mock.timers.tick(1);
  await f.get(path, "GET", 502);
  assert.equal(f.calls.length, 4);
});

test("404 supersedes stale data and expires after one hour", async t => {
  t.mock.timers.enable({ apis: ["Date"], now: 1000 });
  const f = fixture(t);
  await f.get();
  t.mock.timers.tick(8 * day);
  f.reply = () => new Response(null, { status: 404 });
  assert.equal((await f.get(path, "GET", 404)).headers.get("Cache-Control"), "public, max-age=3600");
  t.mock.timers.tick(3599999);
  await f.get(path, "HEAD", 404);
  assert.equal(f.calls.length, 2);
  t.mock.timers.tick(1);
  f.reply = () => Response.json(empty);
  await f.get();
});

test("disabled and missing credential bypass even a warm cache", async t => {
  const f = fixture(t);
  await f.get();
  f.env.DISABLED = "1";
  await f.get(path, "GET", 503);
  delete f.env.DISABLED;
  delete f.env.TMDB_TOKEN;
  await f.get(path, "GET", 503);
  assert.equal(f.clients.length, 1);
  assert.equal(f.calls.length, 1);
});

test("rejected credentials log only the fixed event plus request metrics, rotation retries", async t => {
  const f = fixture(t);
  for (const status of [401, 403]) {
    f.reply = () => new Response(f.env.TMDB_TOKEN, { status });
    await f.get(path, "GET", 503);
    assert.equal(f.logs.at(-2), "credential_rejected");
    f.env.TMDB_TOKEN = randomUUID();
  }
  assert.equal(f.logs.length, 4);
  f.reply = () => Response.json(empty);
  await f.get();
  assert.equal(f.calls[2].headers.Authorization, "Bearer " + f.env.TMDB_TOKEN);
});

test("client and shared upstream budgets reject without fetch, missing bindings fail closed", async t => {
  const f = fixture(t);
  const deny = { limit: async () => ({ success: false }) };
  await f.get();
  f.env.UPSTREAM_LIMITER = deny;
  await f.get();
  await f.get("/v1/movie/1", "GET", 429);
  delete f.env.UPSTREAM_LIMITER;
  await f.get("/v1/movie/1", "GET", 503);
  f.env.RATE_LIMITER = deny;
  await f.get(path, "GET", 429);
  delete f.env.RATE_LIMITER;
  await f.get(path, "GET", 503);
  assert.equal(f.calls.length, 1);
});

test("upstream throttling bounds Retry-After without caching or forwarding arbitrary text", async t => {
  const f = fixture(t);
  for (const [input, expected] of [["0", "1"], ["42", "42"], ["9999999", "300"], [f.env.TMDB_TOKEN, "60"]]) {
    f.reply = () => new Response(null, { status: 429, headers: { "Retry-After": input } });
    assert.equal((await f.get(path, "GET", 503)).headers.get("Retry-After"), expected);
  }
  assert.equal(f.entries.size, 0);
});

test("redirects, transport errors, malformed data and credential echoes are never cached", async t => {
  const f = fixture(t);
  for (const reply of [
    () => Response.redirect("https://example.org/"),
    () => new Response(null, { status: 503 }),
    () => { throw new Error(f.env.TMDB_TOKEN); },
    () => new Response("{"), () => Response.json(null), () => Response.json({ backdrops: [] }),
    () => Response.json({ backdrops: {}, logos: [] }),
    () => Response.json({ logos: [], backdrops: [{ file_path: "/" + f.env.TMDB_TOKEN + ".jpg",
      iso_639_1: null, width: 1, height: 1 }] }),
    () => new Response(JSON.stringify(empty), { headers: { "Content-Length": "2097153" } }),
    () => new Response(JSON.stringify(empty) + " ".repeat(2097152)),
  ]) {
    f.reply = reply;
    await f.get(path, "GET", 502);
    assert.equal(f.calls.at(-1).redirect, "manual");
    assert.equal(f.entries.size, 0);
  }
  f.reply = () => Response.json({ episodes: "bad" });
  await f.get(path + "/season/0", "GET", 502);
});

test("eight second deadline includes reading the upstream body", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  const ready = Promise.withResolvers();
  f.reply = ({ signal }) => new Response(new ReadableStream({
    start(controller) {
      signal.addEventListener("abort", () => controller.error(new Error(f.env.TMDB_TOKEN)));
      ready.resolve(signal);
    },
  }));
  const pending = f.get(path, "GET", 502);
  const signal = await ready.promise;
  t.mock.timers.tick(7999);
  assert.equal(signal.aborted, false);
  t.mock.timers.tick(1);
  await pending;
  assert.equal(signal.aborted, true);
  assert.equal(f.entries.size, 0);
});

test("cache eviction and cache faults cannot bypass the shared budget", async t => {
  const f = fixture(t);
  await f.get();
  f.entries.clear();
  f.reply = () => new Response(null, { status: 500 });
  await f.get(path, "GET", 502);
  globalThis.caches.default = {
    async match() { throw new Error(f.env.TMDB_TOKEN); },
    async put() { throw new Error(f.env.TMDB_TOKEN); },
  };
  f.reply = () => Response.json(empty);
  await f.get();
  assert.deepEqual(f.misses, ["global", "global", "global"]);
});

test("byte limit accepts exactly 2 MiB and rejects chunked multibyte overflow", async t => {
  const f = fixture(t);
  const limit = 2 * 1024 * 1024;
  const json = JSON.stringify({ ...empty, extra: "日" });
  const bytes = new TextEncoder().encode(json);
  const padding = new Uint8Array(limit - bytes.length).fill(32);
  f.reply = () => new Response(new ReadableStream({
    start(controller) {
      controller.enqueue(bytes);
      controller.enqueue(padding);
      controller.enqueue(Uint8Array.of(32));
      controller.close();
    },
  }));
  await f.get(path, "GET", 502);
  f.reply = () => new Response(new Blob([bytes, padding]));
  await f.get();
});

test("a shared upstream read outlives the client that started it", async t => {
  const f = fixture(t);
  const kept = [];
  await worker.fetch(new Request(origin + path), f.env, { waitUntil: p => kept.push(p) });
  assert.equal(kept.length, 1);
  await kept[0];
});
