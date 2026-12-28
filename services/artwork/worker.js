const day = 86400;
const maxBytes = 2 * 1024 * 1024;
const image = /^\/[A-Za-z0-9_-]+\.(jpg|jpeg|png|webp)$/;
const route = /^\/v1\/(tv|movie)\/([1-9]\d{0,7})(?:\/season\/(0|[1-9]\d{0,2}))?$/;

function resource(url) {
  const match = route.exec(url.pathname);
  if (!match) return;
  const [, type, id, season] = match;
  const base = (type === "movie" ? "/movie/" : "/tv/") + Number(id);
  if (season === undefined) {
    return { path: base, suffix: "/images?include_image_language=ja,null", project: pictures };
  }
  if (type === "tv" && Number(season) <= 200) {
    return { path: base + "/season/" + Number(season), suffix: "?language=ja-JP", project: episodes };
  }
}

function validPath(path) {
  return typeof path === "string" && image.test(path);
}

function positive(n) {
  return Number.isSafeInteger(n) && n > 0;
}

function pictures(data) {
  function select(items, logos) {
    return items.filter(p =>
      p && validPath(p.file_path) && positive(p.width) && positive(p.height) &&
      (p.iso_639_1 === null || (logos && p.iso_639_1 === "ja"))
    ).sort((a, b) =>
      Number(b.iso_639_1 === "ja") - Number(a.iso_639_1 === "ja") ||
      votes(b.vote_average) - votes(a.vote_average) ||
      votes(b.vote_count) - votes(a.vote_count)
    ).slice(0, logos ? 6 : 5).map(p => ({
      path: p.file_path, width: p.width, height: p.height, language: p.iso_639_1,
    }));
  }
  return { backdrops: select(data.backdrops, false), logos: select(data.logos, true) };
}

function votes(n) {
  return Number.isFinite(n) && n >= 0 ? n : 0;
}

function airDate(date) {
  if (typeof date !== "string" || !/^\d{4}-\d\d-\d\d$/.test(date)) return null;
  const time = Date.parse(date);
  return Number.isFinite(time) && new Date(time).toISOString().startsWith(date) ? date : null;
}

function episodes(data) {
  return { episodes: data.episodes.filter(e => positive(e?.episode_number)).map(e => ({
    number: e.episode_number, airDate: airDate(e.air_date),
    still: validPath(e.still_path) ? e.still_path : null,
  })) };
}

function answer(status, fields, headers = {}) {
  return { status, body: JSON.stringify({ schemaVersion: 1, ...fields }), headers, cached: false };
}

function failure(status, headers) {
  const error = { 400: "bad_request", 404: "not_found", 405: "bad_request", 429: "rate_limited" };
  return answer(status, { error: error[status] ?? "unavailable" }, headers);
}

async function readJSON(response) {
  if (Number(response.headers.get("Content-Length")) > maxBytes) throw new Error("size");
  const reader = response.body.getReader();
  const decoder = new TextDecoder("utf-8", { fatal: true });
  let size = 0;
  let text = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > maxBytes) throw new Error("size");
    text += decoder.decode(value, { stream: true });
  }
  return JSON.parse(text + decoder.decode());
}

async function upstream(item, token) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await fetch("https://api.themoviedb.org/3" + item.path + item.suffix, {
      headers: { Authorization: "Bearer " + token }, redirect: "manual", signal: controller.signal,
      cache: "no-store",
    });
    switch (response.status) {
      case 404: return failure(404);
      case 401:
      case 403:
        console.log("credential_rejected");
        return failure(503);
      case 429: {
        const retry = response.headers.get("Retry-After");
        const seconds = /^\d+$/.test(retry) ? Math.min(300, Math.max(1, Number(retry))) : 60;
        return failure(503, { "Retry-After": String(seconds) });
      }
      case 200: {
        const result = answer(200, item.project(await readJSON(response)));
        // Even a syntactically valid filename can echo the bearer credential.
        return result.body.includes(token) ? failure(502) : result;
      }
      default: return failure(502);
    }
  } catch {
    return failure(502);
  } finally {
    clearTimeout(timer);
    controller.abort();
  }
}

function freshness(status) {
  return status === 404 ? 3600 : 7 * day;
}

async function lookup(key, item, env) {
  let stale;
  try {
    const hit = await caches.default.match(key);
    if (hit) {
      const age = Math.floor((Date.now() - Number(hit.headers.get("X-Stored-At"))) / 1000);
      const ttl = freshness(hit.status);
      if (age >= 0 && age < 30 * day && [200, 404].includes(hit.status)) {
        const result = { status: hit.status, body: await hit.text(), cached: true };
        if (age < ttl) return { ...result, ttl: ttl - age };
        if (hit.status === 200) stale = { ...result, headers: { "X-Artwork-Stale": "1" } };
      }
    }
  } catch {
    // Edge cache outages should still allow a limited fetch.
  }
  if (!(await env.UPSTREAM_LIMITER.limit({ key: "global" })).success) {
    return stale ?? failure(429);
  }
  const result = await upstream(item, env.TMDB_TOKEN);
  if (result.status >= 500) return stale ?? result;

  // Keep successful entries past their logical expiry for failed refreshes.
  result.ttl = freshness(result.status);
  const retention = result.status === 200 ? 30 * day : result.ttl;
  try {
    await caches.default.put(key, new Response(result.body, {
      status: result.status,
      headers: { "Cache-Control": "public, max-age=" + retention, "X-Stored-At": Date.now().toString() },
    }));
  } catch {
    // The validated answer is still usable.
  }
  return result;
}

function createWorker() {
  const pending = new Map();
  async function handle(request, env, ctx) {
    if (env.DISABLED === "1" || !env.TMDB_TOKEN?.trim()) return failure(503);
    if (!["GET", "HEAD"].includes(request.method)) return failure(405, { Allow: "GET, HEAD" });
    if (request.url.includes("?")) return failure(400);
    const url = new URL(request.url);
    const item = resource(url);
    if (!item) return failure(404);
    const ip = request.headers.get("CF-Connecting-IP") || "unknown";
    if (!(await env.RATE_LIMITER.limit({ key: ip })).success) return failure(429);

    // Share plain data only. Streams belong to their originating request.
    const key = url.origin + "/v1" + item.path;
    if (!pending.has(key)) {
      const shared = lookup(key, item, env).finally(() => pending.delete(key));
      pending.set(key, shared);
      // Others may wait for it after the client that started it has left.
      ctx?.waitUntil(shared.catch(() => {}));
    }
    return pending.get(key);
  }

  return {
    async fetch(request, env, ctx) {
      const start = Date.now();
      const result = await handle(request, env, ctx).catch(() => failure(503));
      const { status, cached, ttl } = result;
      console.log(JSON.stringify({ event: "request", status, duration: Date.now() - start, cached }));
      return new Response(request.method === "HEAD" ? null : result.body, {
        status,
        headers: {
          "Content-Type": "application/json",
          "Cache-Control": ttl ? "public, max-age=" + ttl : "no-store",
          ...result.headers,
        },
      });
    },
  };
}

export default createWorker();
