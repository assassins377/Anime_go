/* Service worker Hentaiplus (ADR 0048). Кэш только публичных безопасных GET.
   Никогда не кэширует /admin, /account, /login, /media (постеры, HLS, аватары), /u (профили), API зрителя, POST, private/no-store.
   Не отдаёт закэшированный каталог без подписанной cookie age_ok=v2… (возрастной барьер; старое v1 не считается).
   Плейсхолдеры __CACHE_VERSION__ и __PRECACHE__ подставляет обработчик /sw.js. */
/* eslint-disable no-unused-vars */
const CACHE_VERSION = '__CACHE_VERSION__';
const PRECACHE = 'hp-precache-' + CACHE_VERSION;
const PAGES = 'hp-pages-' + CACHE_VERSION;
const MAX_PAGES = 30;
const PRECACHE_URLS = __PRECACHE__;

const DENY_PREFIXES = [
  '/admin',
  '/account',
  '/u',
  '/login',
  '/logout',
  '/media/',
  '/views/',
  '/age',
  '/lang',
  '/feedback',
  '/articles'
];

function pathname(req) {
  try {
    return new URL(req.url, self.location.origin).pathname;
  } catch (e) {
    return '';
  }
}

function isSameOrigin(req) {
  try {
    return new URL(req.url, self.location.origin).origin === self.location.origin;
  } catch (e) {
    return false;
  }
}

function isDenied(req) {
  const path = pathname(req);
  const href = req.url;
  if (href.indexOf('.m3u8') !== -1 || href.indexOf('.m4s') !== -1 || /\/hls\/|\.ts($|\?)/.test(href)) {
    return true;
  }
  if (req.destination === 'video' || req.destination === 'audio') {
    return true;
  }
  for (let i = 0; i < DENY_PREFIXES.length; i++) {
    const p = DENY_PREFIXES[i];
    if (p.charAt(p.length - 1) === '/') {
      if (path.indexOf(p) === 0) return true;
    } else if (path === p || path.indexOf(p + '/') === 0) {
      return true;
    }
  }
  return false;
}

// Недавно открытые страницы каталога и тайтла (не серии, не плеер).
function isCatalogOrTitle(path) {
  if (path === '/catalog' || path === '/search' || path === '/genres') return true;
  if (/^\/genres\/[a-z0-9]+(-[a-z0-9]+)*$/.test(path)) return true;
  if (/^\/years\/[0-9]{4}$/.test(path)) return true;
  if (/^\/anime\/[a-z0-9]+(-[a-z0-9]+)*$/.test(path)) return true;
  return false;
}

function isStaticAsset(path) {
  return path.indexOf('/static/') === 0;
}

function cacheControlAllows(res) {
  const cc = (res.headers.get('Cache-Control') || '').toLowerCase();
  if (!cc) return false;
  if (cc.indexOf('no-store') !== -1 || cc.indexOf('private') !== -1 || cc.indexOf('no-cache') !== -1) {
    return false;
  }
  return cc.indexOf('public') !== -1;
}

function hasAgeOk(req) {
  const c = req.headers.get('Cookie') || '';
  // Только подписанное значение v2 (ADR 0084). Неподписанное v1 — как нет cookie.
  return /(^|;\s*)age_ok=v2\.[A-Za-z0-9._~-]+(;|$)/.test(c);
}

function langOf(req) {
  const c = req.headers.get('Cookie') || '';
  const m = c.match(/(^|;\s*)lang=(ru|en)(;|$)/);
  return m ? m[2] : 'ru';
}

function pageKey(req) {
  const u = new URL(req.url, self.location.origin);
  const q = u.search ? u.search + '&' : '?';
  return new Request(u.origin + u.pathname + q + 'hp_lang=' + langOf(req), { method: 'GET' });
}

function canCacheResponse(res) {
  if (!res || res.status !== 200) return false;
  if (res.headers.has('Set-Cookie')) return false;
  if (res.type !== 'basic' && res.type !== 'default' && res.type !== 'cors') return false;
  return cacheControlAllows(res);
}

async function trimPages(cache) {
  const keys = await cache.keys();
  const extra = keys.length - MAX_PAGES;
  for (let i = 0; i < extra; i++) {
    await cache.delete(keys[i]);
  }
}

async function putPage(req, res) {
  const cache = await caches.open(PAGES);
  await cache.put(pageKey(req), res.clone());
  await trimPages(cache);
}

async function matchOffline(req) {
  const lang = langOf(req);
  const urls = [
    self.location.origin + '/offline?hl=' + lang,
    self.location.origin + '/offline'
  ];
  for (let i = 0; i < urls.length; i++) {
    const hit = await caches.match(urls[i]) || await caches.match(pageKey(new Request(urls[i], { method: 'GET' })));
    if (hit) return hit;
  }
  const pre = await caches.open(PRECACHE);
  return (await pre.match('/offline?hl=' + lang)) || (await pre.match('/offline'));
}

async function networkFirstPage(req) {
  try {
    const res = await fetch(req);
    if (canCacheResponse(res) && hasAgeOk(req)) {
      try { await putPage(req, res); } catch (e) { /* квота */ }
    }
    return res;
  } catch (e) {
    if (!hasAgeOk(req)) {
      const off = await matchOffline(req);
      if (off) return off;
      return new Response('Offline', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
    }
    const cached = await caches.match(pageKey(req));
    if (cached) return cached;
    const off = await matchOffline(req);
    if (off) return off;
    return new Response('Offline', { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
  }
}

async function staleOrNetworkStatic(req) {
  const cached = await caches.match(req);
  try {
    const res = await fetch(req);
    if (canCacheResponse(res) && isStaticAsset(pathname(req))) {
      const c = await caches.open(PRECACHE);
      try { await c.put(req, res.clone()); } catch (e) { /* квота */ }
    }
    return res;
  } catch (e) {
    if (cached) return cached;
    throw e;
  }
}

self.addEventListener('install', function (event) {
  event.waitUntil((async function () {
    const c = await caches.open(PRECACHE);
    await c.addAll(PRECACHE_URLS);
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', function (event) {
  event.waitUntil((async function () {
    const keys = await caches.keys();
    await Promise.all(keys.filter(function (k) {
      return k !== PRECACHE && k !== PAGES;
    }).map(function (k) { return caches.delete(k); }));
    const pages = await caches.open(PAGES);
    await trimPages(pages);
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', function (event) {
  const req = event.request;
  if (req.method !== 'GET' || !isSameOrigin(req)) return;
  const path = pathname(req);
  if (path === '/sw.js') return;
  if (isDenied(req)) return;
  if (req.mode === 'navigate' && isCatalogOrTitle(path)) {
    event.respondWith(networkFirstPage(req));
    return;
  }
  if (path === '/offline' || isStaticAsset(path) || path === '/manifest.webmanifest') {
    event.respondWith(staleOrNetworkStatic(req));
  }
});
