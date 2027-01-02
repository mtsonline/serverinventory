// The app view, as in the installed app: every area with the keyboard, without a connection, in forced colours.
import { createServer } from 'node:http';
import { test, expect } from '@playwright/test';
import { loginByCommand, checkA11y, menu, track, writeRequests } from './helpers.js';

const admin = 'admin@example.com';
test.beforeEach(({ page }) => track(page));
test.afterAll(() => writeRequests());

/** Tab through the page: what has the focus has a sign and is not behind the bars at the top and bottom (WCAG 2.4.7, 2.4.11). */
async function walk(page, name) {
  const steps = await page.evaluate(() => document.querySelectorAll('a[href], button, input, select, textarea, summary, [tabindex="0"]').length);
  for (let i = 0; i < Math.min(steps, 60); i++) {
    await page.keyboard.press('Tab');
    const bad = await page.evaluate(() => {
      const e = document.activeElement;
      if (!e || e === document.body) return null;
      const style = getComputedStyle(e), b = e.getBoundingClientRect();
      if (style.outlineStyle === 'none' || !parseFloat(style.outlineWidth)) return `no sign: ${e.outerHTML.slice(0, 120)}`;
      if (e.closest('.topbar, .tabbar, .skip-link') || b.height > innerHeight / 2) return null;
      const top = document.querySelector('.topbar').getBoundingClientRect().bottom, bar = document.querySelector('.tabbar').getBoundingClientRect();
      const bottom = bar.height ? bar.top : innerHeight;
      return b.top < top - 1 || b.bottom > bottom + 1 ? `covered (${Math.round(b.top)} to ${Math.round(b.bottom)}, free ${Math.round(top)} to ${Math.round(bottom)}): ${e.outerHTML.slice(0, 120)}` : null;
    });
    expect(bad, name).toBeNull();
  }
}

test('app view: starts by itself when installed, all areas with the keyboard on 320 px', async ({ page }) => {
  test.setTimeout(150_000);
  await loginByCommand(page, admin);
  const bar = page.getByRole('navigation', { name: 'Bereiche' });
  await expect(bar).toBeHidden(); // a browser on a desk: web view
  // installed on the home screen, as the browser says it on an iPhone
  await page.addInitScript(() => Object.defineProperty(navigator, 'standalone', { get: () => true }));
  await page.reload();
  await expect(bar).toBeVisible();
  await page.setViewportSize({ width: 320, height: 640 });
  for (const [name, title] of [['Server', 'Server'], ['Profil', 'Profil'], ['Verwaltung', 'Verwaltung'], ['Übersicht', 'Übersicht']]) {
    await bar.getByRole('link', { name }).click();
    await expect(page.getByRole('heading', { level: 1, name: title, exact: true })).toBeFocused();
    await expect(bar.getByRole('link', { name })).toHaveAttribute('aria-current', 'page');
  }
  // a page below an area: the bar still shows the area, for the eyes as well
  await page.goto('/#/admin/audit');
  await expect(bar.getByRole('link', { name: 'Verwaltung' })).toHaveAttribute('aria-current', 'true');
  expect(await bar.getByRole('link', { name: 'Verwaltung' }).evaluate(a => getComputedStyle(a).boxShadow)).toContain('inset');
  // what is in the bar is not in the menu as well; the rest is
  await page.getByRole('button', { name: 'Menü' }).click();
  await expect(page.locator('#nav').getByRole('link', { name: 'Profil' })).toBeHidden();
  await page.keyboard.press('Escape');
  await page.goto('/#/about');
  for (const at of ['', 'hosts', 'hosts?view=cards', 'warnings', 'warnings?view=cards', 'changes', 'calendar', 'contacts', 'connections', 'views', 'setup', 'profile', 'admin/audit', 'admin/mail', 'maintenance', 'backups']) {
    await page.goto(`/#/${at}`);
    // not toBeFocused(): Tab may have left the page for the browser
    await expect.poll(() => page.evaluate(() => document.activeElement.tagName)).toBe('H1');
    await page.waitForLoadState('networkidle');
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${at} is wider than the screen`).toBeLessThanOrEqual(0);
    await walk(page, `#/${at}`);
    await page.evaluate(() => { document.activeElement.blur(); scrollTo(0, 0); }); // the skip link covers the menu while it has the focus
    await checkA11y(page, `${at || 'start'} in the app view`);
  }
});

test('dialogs: Enter saves, a missing entry is said, the focus comes back', async ({ page }) => {
  await loginByCommand(page, admin);
  await menu(page, 'Listen');
  const add = page.getByRole('button', { name: 'Liste anlegen' }), dlg = page.getByRole('dialog');
  await add.click();
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(dlg.getByRole('alert')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(add).toBeFocused();
  await add.click();
  await dlg.getByLabel(/^Name/).fill('Mit Enter');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { level: 1, name: 'Mit Enter' })).toBeVisible();
  // a filter without a search field: the focus goes to the filter when it is reset
  await page.goto('/#/warnings?state=resolved');
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await expect(page.locator('.filters :focus')).toHaveCount(1);
});

test('without a connection the installed app opens, says so and goes on by itself', async ({ page, context }) => {
  await loginByCommand(page, admin);
  await page.evaluate(() => navigator.serviceWorker.ready);
  await page.reload();
  await page.waitForFunction(() => !!navigator.serviceWorker.controller);
  await context.setOffline(true);
  await expect(page.locator('#offline')).toContainText('Keine Verbindung');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Fehler' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Erneut versuchen' })).toBeVisible();
  await expect(page).toHaveTitle('Fehler – Serverinventar');
  await checkA11y(page, 'start without a connection');
  await context.setOffline(false); // the browser says so with an event of its own
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
});

test('a new version is taken over completely or not at all', async ({ browser }) => {
  // the app behind a small server that changes what a new version would change
  const app = 'http://localhost:8091', next = 'serverinventory-v99.0.0';
  let sw = false, page99 = false, broken = '';
  const server = createServer(async (req, res) => {
    if (broken && req.url === broken) { res.writeHead(502).end(); return; }
    const r = await fetch(app + req.url);
    let body = Buffer.from(await r.arrayBuffer());
    if (sw && req.url === '/sw.js') body = Buffer.from(String(body).replace(/serverinventory-v[\d.]+/, next));
    if (page99 && req.url === '/') body = Buffer.from(String(body).replace(/(name="app-version" content=")[\d.]+/, '$199.0.0'));
    res.writeHead(r.status, { 'content-type': r.headers.get('content-type') || '', 'cache-control': 'no-cache' }).end(body);
  });
  await new Promise(res => { server.listen(8077, 'localhost', res); });
  const context = await browser.newContext({ locale: 'de-AT' });
  try {
    const page = await context.newPage();
    await page.goto('http://localhost:8077/');
    await page.evaluate(() => navigator.serviceWorker.ready);
    await page.reload();
    await page.waitForFunction(() => !!navigator.serviceWorker.controller);
    const before = await page.evaluate(() => caches.keys());
    expect(before).toHaveLength(1);
    // looks for a new version and waits until it is installed or refused
    const look = () => page.evaluate(async () => {
      const reg = await navigator.serviceWorker.getRegistration();
      let found = 0;
      reg.addEventListener('updatefound', () => { found++; });
      await reg.update().catch(() => {});
      for (let i = 0; i < 100 && (!found || reg.installing); i++) await new Promise(res => { setTimeout(res, 50); });
      return { found, keys: await caches.keys() };
    });
    const opensOffline = async () => {
      await context.setOffline(true);
      await page.reload();
      await expect(page.getByRole('heading', { level: 1, name: 'Fehler' })).toBeVisible();
      await page.goto('http://localhost:8077/index.html');
      await expect(page.getByRole('heading', { level: 1, name: 'Fehler' })).toBeVisible();
      await context.setOffline(false);
      await expect(page.getByLabel('E-Mail-Adresse')).toBeVisible(); // it goes on by itself
    };
    await opensOffline();
    sw = true; broken = '/js/ui.js'; // one file does not arrive
    expect(await look()).toEqual({ found: 1, keys: before });
    broken = '';
    await opensOffline();
    // all arrive, but the page is still the one of the version before
    expect(await look()).toEqual({ found: 1, keys: before });
    await opensOffline();
    page99 = true; // now it is complete: the page loads again by itself
    await page.evaluate(() => navigator.serviceWorker.getRegistration().then(reg => { reg.update(); }));
    await expect.poll(() => page.evaluate(() => caches.keys()).catch(() => null)).toEqual([next]);
    await expect(page.getByRole('heading', { level: 2, name: 'Serverinventar aktualisiert' }).or(page.getByLabel('E-Mail-Adresse')).first()).toBeVisible();
  } finally { await context.close(); server.close(); server.closeAllConnections(); }
});

test('administration: saves run one after the other, and nothing typed is replaced', async ({ page }) => {
  await loginByCommand(page, admin);
  await menu(page, 'Aufbewahrung');
  const dlg = page.getByRole('dialog'), mailDays = page.getByLabel('Empfänger und Betreff gesendeter Mails (Tage)');
  let goOn;
  // leaving with "save" while an older save is on its way: one after the other, the newer one counts
  const puts = [];
  goOn = null;
  await page.route('**/api/v1/retention', async (r) => {
    if (r.request().method() === 'PUT') { puts.push(r.request().postDataJSON().mail_days); if (puts.length === 1) await new Promise(res => { goOn = res; }); }
    await r.continue();
  });
  await mailDays.fill('94');
  await page.locator('form').filter({ has: mailDays }).getByRole('button', { name: 'Speichern' }).click();
  await expect.poll(() => !!goOn).toBe(true);
  await mailDays.fill('95');
  await page.evaluate(() => { location.hash = '#/help'; });
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await page.evaluate(() => new Promise(res => { setTimeout(res, 300); }));
  expect(puts).toEqual([94]);
  goOn();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
  expect(puts).toEqual([94, 95]);
  // without anything typed meanwhile the save that waits has nothing left to do
  await menu(page, 'Aufbewahrung');
  await expect(mailDays).toHaveValue('95');
  puts.length = 0; goOn = null;
  await mailDays.fill('93');
  await page.locator('form').filter({ has: mailDays }).getByRole('button', { name: 'Speichern' }).click();
  await expect.poll(() => !!goOn).toBe(true);
  await page.evaluate(() => { location.hash = '#/help'; });
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  goOn();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
  expect(puts).toEqual([93]);
  await page.unroute('**/api/v1/retention');
  // left while it was loading and opened again: the older answer does not replace what was typed meanwhile
  let late, loads = 0;
  await page.route('**/api/v1/retention', async (r) => { if (++loads === 1) await new Promise(res => { late = res; }); await r.continue(); });
  await page.evaluate(() => { location.hash = '#/admin/retention'; });
  await expect.poll(() => !!late).toBe(true);
  await page.evaluate(() => { location.hash = '#/admin/session'; });
  await expect(page.getByRole('heading', { level: 1, name: 'Angemeldet bleiben' })).toBeVisible();
  await page.evaluate(() => { location.hash = '#/admin/retention'; });
  await mailDays.fill('77');
  const lateAnswer = page.waitForResponse(r => r.url().endsWith('/api/v1/retention'));
  late();
  await (await lateAnswer).finished();
  await page.evaluate(() => new Promise(res => { setTimeout(res, 100); }));
  await expect(mailDays).toHaveValue('77');
  await page.unroute('**/api/v1/retention');
  await page.evaluate(() => { location.hash = '#/help'; });
  await dlg.getByRole('button', { name: 'Verwerfen' }).click();
  await menu(page, 'Aufbewahrung');
  await expect(page.getByRole('heading', { level: 1, name: 'Aufbewahrung' })).toBeVisible();
  // typed in the page still shown while the next one loads: it stays, and the person is asked
  late = null;
  await page.route('**/api/v1/session-days', async (r) => { await new Promise(res => { late = res; }); await r.continue(); }, { times: 1 });
  await page.evaluate(() => { location.hash = '#/admin/session'; });
  await expect.poll(() => !!late).toBe(true);
  await mailDays.fill('78');
  late();
  await dlg.getByRole('button', { name: 'Weiter bearbeiten' }).click();
  await expect(mailDays).toHaveValue('78');
  await expect(page).toHaveURL(/#\/admin\/retention$/);
  await page.evaluate(() => { location.hash = '#/help'; });
  await dlg.getByRole('button', { name: 'Verwerfen' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
});

test('a page that arrives late replaces neither the newer one nor what was typed there', async ({ page }) => {
  await loginByCommand(page, admin);
  await page.goto('/#/admin');
  await expect(page.getByRole('heading', { level: 1, name: 'Verwaltung' })).toBeVisible();
  const late = async () => { // the groups take long
    let goOn = null;
    await page.route('**/api/v1/groups', async (r) => { await new Promise(res => { goOn = res; }); await r.continue(); }, { times: 1 });
    await page.evaluate(() => { location.hash = '#/admin/groups'; });
    await expect.poll(() => !!goOn).toBe(true);
    return async () => {
      const done = page.waitForResponse(r => r.url().endsWith('/api/v1/groups'));
      goOn();
      await (await done).finished();
      await page.evaluate(() => new Promise(res => { setTimeout(res, 300); }));
    };
  };
  const mailDays = page.getByLabel('Empfänger und Betreff gesendeter Mails (Tage)');
  let arrive = await late();
  await page.evaluate(() => { location.hash = '#/admin/retention'; });
  await mailDays.fill('66');
  await arrive();
  await expect(mailDays).toHaveValue('66');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page).toHaveURL(/#\/admin\/retention$/);
  await page.evaluate(() => { location.hash = '#/help'; });
  await page.getByRole('dialog', { name: 'Änderungen speichern?' }).getByRole('button', { name: 'Verwerfen' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
  arrive = await late();
  await page.evaluate(() => { location.hash = '#/help'; });
  await arrive();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
});

test('a new preset is created once, and a new token keeps what was chosen above', async ({ page }) => {
  await loginByCommand(page, admin);
  await page.evaluate(async () => { for (const p of await (await fetch('api/v1/presets')).json()) await fetch(`api/v1/presets/${p.id}`, { method: 'DELETE', headers: { 'X-Requested-With': 'serverinventory' } }); });
  await page.evaluate(() => { location.hash = '#/admin/presets/new'; });
  let goOn, created = 0;
  await page.route('**/api/v1/presets', async (r) => { if (r.request().method() === 'POST') { created++; await new Promise(res => { goOn = res; }); } await r.continue(); });
  const fixed = page.getByRole('checkbox', { name: /^Fest/ }).first();
  await fixed.check();
  await page.getByRole('button', { name: 'Speichern' }).click();
  await expect.poll(() => !!goOn).toBe(true);
  await page.evaluate(() => { location.hash = '#/help'; });
  await page.getByRole('dialog', { name: 'Änderungen speichern?' }).getByRole('button', { name: 'Speichern' }).click();
  await page.evaluate(() => new Promise(res => { setTimeout(res, 200); }));
  goOn();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
  expect(created).toBe(1);
  expect(await page.evaluate(async () => { const l = await (await fetch('api/v1/presets')).json(); for (const p of l) await fetch(`api/v1/presets/${p.id}`, { method: 'DELETE', headers: { 'X-Requested-With': 'serverinventory' } }); return l.length; })).toBe(1);
  // SCIM: only the tokens are drawn anew
  await page.evaluate(() => { location.hash = '#/admin/scim'; });
  const link = page.getByLabel('Vorhandene Konten');
  const was = await link.isChecked();
  await link.setChecked(!was);
  await page.getByRole('button', { name: 'Neuer Token' }).click();
  const dlg = page.getByRole('dialog');
  await dlg.getByLabel('Name des Tokens').fill('Nebenbei');
  await dlg.getByRole('button', { name: 'Token erzeugen' }).click();
  await dlg.getByRole('button', { name: 'Schließen' }).click();
  await expect(page.getByRole('row', { name: /Nebenbei/ })).toBeVisible();
  await page.getByRole('button', { name: 'Löschen Nebenbei' }).click();
  await dlg.getByRole('button', { name: 'Löschen' }).click();
  await expect(page.getByRole('row', { name: /Nebenbei/ })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Neuer Token' })).toBeFocused();
  expect(await link.isChecked()).toBe(!was);
  await page.evaluate(() => { location.hash = '#/help'; });
  await dlg.getByRole('button', { name: 'Verwerfen' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
});

test('forced colours: bars and dialogs are not transparent', async ({ page }) => {
  await loginByCommand(page, admin);
  await page.emulateMedia({ forcedColors: 'active' });
  await page.evaluate(() => localStorage.setItem('si-view', 'app'));
  await page.reload();
  await expect(page.getByRole('navigation', { name: 'Bereiche' })).toBeVisible();
  await page.getByRole('button', { name: 'Menü' }).click();
  for (const el of ['.topbar', '.tabbar', '#menu']) expect(await page.locator(el).evaluate(e => getComputedStyle(e).backgroundColor), el).toMatch(/^rgb\(/);
});
