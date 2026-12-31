// Service Worker: App-Dateien offline bereithalten und Updates selbst übernehmen.
// Strategie: zuerst aus dem Netz (immer aktuell), offline aus dem Speicher.
// Die API (/api/) wird nie zwischengespeichert. VERSION und SHELL setzt tools/release.mjs.
const VERSION = 'serverinventory-v0.28.2';
const SHELL = [
  './',
  'index.html',
  'app.css',
  'manifest.webmanifest',
  'js/admin/audit.js',
  'js/admin/branding.js',
  'js/admin/directory.js',
  'js/admin/groups.js',
  'js/admin/index.js',
  'js/admin/login.js',
  'js/admin/mail.js',
  'js/admin/presets.js',
  'js/admin/rolepick.js',
  'js/admin/roles.js',
  'js/admin/scim.js',
  'js/admin/settings.js',
  'js/admin/users.js',
  'js/api.js',
  'js/app.js',
  'js/appview.js',
  'js/backups/common.js',
  'js/backups/list.js',
  'js/backups/places.js',
  'js/connect/common.js',
  'js/connect/connections.js',
  'js/connect/helpers.js',
  'js/connect/keys.js',
  'js/connect/outposts.js',
  'js/connect/ownnet.js',
  'js/connect/scan.js',
  'js/connect/settings.js',
  'js/connect/status.js',
  'js/dom.js',
  'js/doors/common.js',
  'js/doors/list.js',
  'js/folders/common.js',
  'js/folders/folder.js',
  'js/folders/list.js',
  'js/folders/suspects.js',
  'js/folders/watches.js',
  'js/fresh.js',
  'js/i18n.js',
  'js/inventory/areas.js',
  'js/inventory/common.js',
  'js/inventory/contacts.js',
  'js/inventory/flaws.js',
  'js/inventory/host.js',
  'js/inventory/hosts.js',
  'js/inventory/index.js',
  'js/inventory/items.js',
  'js/inventory/notes.js',
  'js/inventory/targets.js',
  'js/inventory/tests.js',
  'js/layout/common.js',
  'js/layout/editor.js',
  'js/layout/pages.js',
  'js/layout/tiles.js',
  'js/lists/calendar.js',
  'js/lists/common.js',
  'js/lists/history.js',
  'js/lists/kinds.js',
  'js/lists/list.js',
  'js/lists/search.js',
  'js/lists/shares.js',
  'js/lists/updates.js',
  'js/notify.js',
  'js/passkey.js',
  'js/privacy/common.js',
  'js/privacy/detail.js',
  'js/privacy/list.js',
  'js/privacy/register.js',
  'js/pwa.js',
  'js/sources/common.js',
  'js/sources/sources.js',
  'js/sources/suggestions.js',
  'js/state.js',
  'js/ui.js',
  'js/views/contactmail.js',
  'js/views/help.js',
  'js/views/home.js',
  'js/views/login.js',
  'js/views/profile.js',
  'js/warn/common.js',
  'js/warn/list.js',
  'js/warn/maintenance.js',
  'js/warn/notices.js',
  'js/warn/rules.js',
  'i18n/de.json',
  'i18n/en.json',
  'icons/badge-96.png',
  'icons/icon-180.png',
  'icons/icon-192.png',
  'icons/icon-512.png',
  'icons/icon-maskable-512.png',
  'icons/icon.svg',
  'icons/logo.svg',
];

self.addEventListener('install', e => {
  e.waitUntil(caches.open(VERSION)
    .then(c => Promise.all(SHELL.map(u => fetch(new Request(u, { cache: 'reload' })).then(r => r.ok && c.put(u, r)).catch(() => {}))))
    .then(() => self.skipWaiting()));
});

self.addEventListener('activate', e => {
  e.waitUntil(caches.keys().then(keys => Promise.all(keys.filter(k => k !== VERSION).map(k => caches.delete(k)))).then(() => self.clients.claim()));
});

self.addEventListener('fetch', e => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== location.origin || url.pathname.startsWith('/api/')) return;
  e.respondWith((async () => {
    const cache = await caches.open(VERSION);
    try {
      const res = await fetch(new Request(e.request, { cache: 'no-cache' }));
      if (res.ok) cache.put(e.request, res.clone());
      return res;
    } catch {
      return (await cache.match(e.request, { ignoreSearch: true })) || (e.request.mode === 'navigate' ? cache.match('index.html') : Response.error());
    }
  })());
});

// Mitteilungen (Web Push): Titel, Text und Link kommen verschlüsselt vom Server.
self.addEventListener('push', e => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch { /* ignore */ }
  e.waitUntil(self.registration.showNotification(m.title || 'Serverinventar', {
    body: m.body || '', icon: 'icons/icon-192.png', badge: 'icons/badge-96.png', data: { url: m.url || './' },
  }));
});

// Tippen auf die Mitteilung: die App (oder ein offenes Fenster) zeigt den Link; nur eigene Adressen.
self.addEventListener('notificationclick', e => {
  e.notification.close();
  let url = new URL('./', self.registration.scope).href;
  try { const u = new URL(e.notification.data.url, self.registration.scope); if (u.origin === location.origin) url = u.href; } catch { /* ignore */ }
  e.waitUntil((async () => {
    const all = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const c of all) {
      if (new URL(c.url).origin !== location.origin) continue;
      // an open app shows the page itself (navigate() is not reliable in every browser)
      await c.focus().catch(() => {});
      c.postMessage({ type: 'open', url });
      return;
    }
    return self.clients.openWindow(url);
  })());
});
