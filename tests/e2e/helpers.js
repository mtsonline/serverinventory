import { execFileSync } from 'node:child_process';
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import AxeBuilder from '@axe-core/playwright';
import { expect } from '@playwright/test';

const MAILDIR = process.env.SI_E2E_MAILDIR || '/tmp/si-e2e-mail';

/** Waits for the newest login link mailed to an address (the outbox sends in the background). */
export const loginLink = (email, after = 0) => mailLink(email, after, /#\/login\/([\w-]+)/);

/** Waits for the newest mail to an address with a link matching re and returns its first group. */
export async function mailLink(email, after, re) {
  for (let i = 0; i < 100; i++) {
    let files = [];
    try { files = readdirSync(MAILDIR).filter(f => f.endsWith('.eml')).sort(); } catch {}
    for (const f of files.reverse()) {
      if (Number(f.split('-')[0]) / 1e6 < after) continue;
      const raw = readFileSync(join(MAILDIR, f), 'utf8');
      const cut = raw.indexOf('\r\n\r\n');
      const head = raw.slice(0, cut), body = raw.slice(cut + 4);
      if (!head.includes(`To: <${email}>`)) continue;
      const text = body.replace(/=\r\n/g, '').replace(/=([0-9A-F]{2})/g, (_, h) => String.fromCharCode(parseInt(h, 16)));
      const m = text.match(re);
      if (m) return m[1];
    }
    await new Promise(r => setTimeout(r, 200));
  }
  throw new Error(`no link ${re} for ${email}`);
}

/** Logs in by e-mail link through the user interface. */
export async function loginByMail(page, email) {
  const t0 = Date.now();
  await page.goto('/');
  // the passkey offer after a mail-link login is checked in the login test only
  await page.evaluate(() => localStorage.setItem('si-pk-asked', '1'));
  await page.getByLabel('E-Mail-Adresse').fill(email);
  await page.getByRole('button', { name: 'Anmelde-Link senden' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Link unterwegs' })).toBeVisible();
  const token = await loginLink(email, t0);
  await page.goto('/#/login/' + token);
  await page.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
}

/** Logs in with a link from the command line: no mail, so the limit of links per address does not count. */
export async function loginByCommand(page, email) {
  const env = { ...process.env, SI_DATABASE_URL: dbURL(), SI_BASE_URL: 'http://localhost:8091', SI_SMTP_URL: `file://${MAILDIR}`, SI_MAIL_FROM: 'noreply@example.com' };
  const link = execFileSync('/tmp/serverinventory-e2e', ['login-link', email], { env }).toString().match(/#\/login\/[\w-]+/)[0];
  await page.goto('/');
  await page.evaluate(() => localStorage.setItem('si-pk-asked', '1'));
  await page.goto('/' + link);
  await page.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
}

/** axe with the WCAG 2.2 A/AA rules; fails on any violation. */
export async function checkA11y(page, what) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice']).analyze();
  const v = r.violations.map(x => `${x.id}: ${x.nodes.map(n => n.target.join(' ')).join(', ')}`);
  expect(v, `axe violations in ${what}`).toEqual([]);
  // a value that was forgotten: h() and page() leave out null, replaceChildren() writes it
  const stray = await page.evaluate(() => [...document.querySelectorAll('main, dialog[open]')].flatMap(m => m.innerText.split('\n')).filter(l => /^\s*(null|undefined|NaN)\s*$|\[object |\bundefined\b/.test(l)));
  expect(stray, `stray values in ${what}`).toEqual([]);
  // every visible checkbox or radio button stays on the same line as its text
  const off = await page.evaluate(() => [...document.querySelectorAll('input[type=checkbox], input[type=radio]')].filter(i => i.offsetParent).flatMap(i => {
    const l = i.labels?.[0];
    if (!l || !l.offsetParent) return [];
    const a = i.getBoundingClientRect(), b = l.getBoundingClientRect();
    return b.top < a.bottom && b.bottom > a.top && b.left >= a.right - 1 ? [] : [l.textContent.trim().slice(0, 40)];
  }));
  expect(off, `checkbox text not beside its box in ${what}`).toEqual([]);
}

/** Opens the main menu and activates an entry (link or button). */
export async function menu(page, name, role = 'link') {
  await page.getByRole('button', { name: /^(Menü|Menu)$/ }).click();
  const dlg = page.getByRole('dialog', { name: 'Serverinventar' });
  const target = dlg.getByRole(role, { name, exact: true });
  // the pages of the administration are inside "Verwaltung", saved views inside "Ansichten": open what is closed until the entry shows
  for (const b of await dlg.locator('#nav .disclosure').all()) {
    if (!(await target.isVisible()) && await b.getAttribute('aria-expanded') === 'false') await b.click();
  }
  await target.click();
  await expect(dlg).toBeHidden();
}

/** Does something that saves and waits for the answer of the server ("Gespeichert" may still stand there from before). */
export async function saves(page, path, action) {
  const answer = page.waitForResponse(r => r.url().endsWith('/api/v1' + path) && r.request().method() !== 'GET');
  await action();
  expect((await answer).ok()).toBe(true);
}

/** The database of the browser tests. */
const dbURL = () => (process.env.SI_E2E_ADMIN_URL || 'postgres://si:si@localhost:5432/si?sslmode=disable').replace(/\/[^/?]*(\?|$)/, '/si_e2e$1');

/** Puts data into the database that no server of the tests has. */
export const sql = (text) => execFileSync('psql', ['-q', '-At', '-v', 'ON_ERROR_STOP=1', dbURL(), '-c', text]).toString().trim();

/** Makes all logins older than 15 minutes, so changes that give access need a fresh one. */
export function ageLogins() {
  sql("UPDATE sessions SET created_at = created_at - interval '16 minutes'");
}

/** Test browsers reach no push service: the browser side of a subscription is simulated
 *  (kept across reloads); the app and the server do everything else for real. */
export async function fakePushService(page) {
  await page.addInitScript(() => {
    Object.defineProperty(Notification, 'permission', { get: () => localStorage.getItem('e2e-permission') || 'default' });
    Notification.requestPermission = async () => { localStorage.setItem('e2e-permission', 'granted'); return 'granted'; };
    const b64 = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
    const wrap = (json) => json && ({ endpoint: json.endpoint, toJSON: () => json, unsubscribe: async () => { localStorage.removeItem('e2e-push'); return true; } });
    window.PushManager ||= function PushManager() {};
    const manager = {
      getSubscription: async () => wrap(JSON.parse(localStorage.getItem('e2e-push'))),
      subscribe: async ({ applicationServerKey }) => {
        if (applicationServerKey.byteLength !== 65) throw new Error('wrong server key');
        const pair = await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits']);
        const json = { endpoint: 'https://fcm.googleapis.com/fcm/send/e2e-' + crypto.randomUUID(), expirationTime: null,
          keys: { p256dh: b64(await crypto.subtle.exportKey('raw', pair.publicKey)), auth: b64(crypto.getRandomValues(new Uint8Array(16))) } };
        localStorage.setItem('e2e-push', JSON.stringify(json));
        return wrap(json);
      },
    };
    Object.defineProperty(ServiceWorkerRegistration.prototype, 'pushManager', { get: () => manager });
  });
}

const uiRequests = [];

/** Records the API requests of a page or browser context for tools/uicoverage. */
export function track(target) {
  target.on('response', res => {
    const u = new URL(res.url());
    if (u.pathname.startsWith('/api/')) uiRequests.push({ method: res.request().method(), path: u.pathname, status: res.status() });
  });
  return target;
}

/** Opens a page in a new browser context whose API requests are recorded. */
export async function newPage(browser) {
  return (await track(await browser.newContext({ locale: 'de-AT' }))).newPage();
}

/** Adds the recorded requests to SI_E2E_UI_REQUESTS (if set; serve.sh starts with an empty file). */
export function writeRequests() {
  const file = process.env.SI_E2E_UI_REQUESTS;
  if (!file) return;
  let before = [];
  try { before = JSON.parse(readFileSync(file, 'utf8')); } catch { /* the first test file */ }
  writeFileSync(file, JSON.stringify([...before, ...uiRequests.splice(0)]));
}
