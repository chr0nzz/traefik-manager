const CACHE_NAME = 'traefik-manager-v2.0.0-beta.4';

const HOME = new URL('.', self.location).pathname;

function isStaticFile(request) {
    const url = new URL(request.url);
    return request.method === 'GET' && url.origin === self.location.origin && url.pathname.startsWith(HOME);
}

async function keepOnlyStaticFiles() {
    const names = await caches.keys();
    await Promise.all(names.filter(name => name !== CACHE_NAME).map(name => caches.delete(name)));
    const cache = await caches.open(CACHE_NAME);
    const stored = await cache.keys();
    await Promise.all(stored.filter(request => !isStaticFile(request)).map(request => cache.delete(request)));
}

async function networkFirst(request) {
    try {
        const response = await fetch(request);
        if (response.status === 421) return (await caches.match(request)) || response;
        if (response.status === 200 && !response.redirected) {
            const copy = response.clone();
            caches.open(CACHE_NAME).then(cache => cache.put(request, copy)).catch(() => {});
        }
        return response;
    } catch (e) {
        const stored = await caches.match(request);
        if (stored) return stored;
        throw e;
    }
}

async function pageTwice(request) {
    const response = await fetch(request);
    return response.status === 421 ? fetch(request) : response;
}

self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', event => {
    event.waitUntil(keepOnlyStaticFiles().then(() => self.clients.claim()));
});

self.addEventListener('fetch', event => {
    if (isStaticFile(event.request)) event.respondWith(networkFirst(event.request));
    else if (event.request.mode === 'navigate' && event.request.method === 'GET') event.respondWith(pageTwice(event.request));
});
