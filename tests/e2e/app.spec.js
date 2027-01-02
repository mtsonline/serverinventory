import { test, expect } from '@playwright/test';
import { loginByMail, loginLink, checkA11y, menu, ageLogins, fakePushService, track, newPage, saves, writeRequests } from './helpers.js';

test.describe.configure({ mode: 'serial' });

// API requests of the pages, for the coverage check of the interface (tools/uicoverage)
test.beforeEach(({ context }) => { track(context); });
test.afterAll(() => writeRequests());

// if a test fails: show what may block the page (open dialogs, inert content, animations, hit tests)
test.afterEach(async ({ page }, info) => {
  if (info.status === info.expectedStatus || page.isClosed()) return;
  const state = await page.evaluate(() => ({
    openDialogs: [...document.querySelectorAll('dialog[open]')].map(d => ({ id: d.id, cls: d.className, label: d.getAttribute('aria-labelledby'),
      display: getComputedStyle(d).display, modal: d.matches(':modal'), text: d.textContent.slice(0, 80) })),
    inert: [...document.querySelectorAll('[inert]')].map(e => e.tagName + '#' + e.id),
    animations: document.getAnimations().map(a => ({ target: a.effect?.target?.tagName, state: a.playState, time: a.currentTime })),
    pointerNone: [...document.querySelectorAll('body, body > *, main, main > *')].filter(e => getComputedStyle(e).pointerEvents === 'none').map(e => e.tagName + '.' + e.className),
    centerHit: document.elementsFromPoint(innerWidth / 2, innerHeight / 2).slice(0, 4).map(e => e.tagName + '.' + e.className),
    scroll: [scrollX, scrollY, innerWidth, innerHeight, document.documentElement.scrollWidth, document.documentElement.scrollHeight],
    main: (() => { const m = document.querySelector('main'), r = m.getBoundingClientRect(), cs = getComputedStyle(m); return [r.x, r.y, r.width, r.height, cs.transform, cs.visibility, cs.display, cs.contentVisibility]; })(),
    buttons: [...document.querySelectorAll('main button')].slice(-3).map(b => { const r = b.getBoundingClientRect(); return [b.textContent, r.x, r.y, r.width, r.height, document.elementsFromPoint(r.x + r.width / 2, r.y + r.height / 2).slice(0, 3).map(e => e.tagName + '.' + e.className)]; }),
    active: document.activeElement?.tagName + '.' + document.activeElement?.className,
    modal: [...document.querySelectorAll(':modal')].map(e => e.tagName + '#' + e.id),
    menu: (() => { const d = document.getElementById('menu'); return [d.open, d.matches(':modal'), getComputedStyle(d).display, d.getAnimations().length]; })(),
    interactivity: [getComputedStyle(document.querySelector('main')).interactivity, getComputedStyle(document.body).interactivity],
    topHit: document.elementsFromPoint(60, 30).slice(0, 3).map(e => e.tagName + '.' + e.className),
    mainParent: document.querySelector('main').parentElement?.tagName, mains: document.querySelectorAll('main').length,
    focusable: (() => { const b = document.querySelector('main button'); b?.focus(); return document.activeElement === b; })(),
    afterReset: (() => { const d = document.createElement('dialog'); document.body.append(d); d.showModal(); d.close(); d.remove();
      return document.elementsFromPoint(innerWidth / 2, innerHeight / 2).slice(0, 3).map(e => e.tagName + '.' + e.className); })(),
  })).catch(e => String(e));
  console.log('PAGE STATE AFTER FAILURE', JSON.stringify(state));
  if (!process.env.CI) await page.screenshot({ path: 'test-results/page-after-failure.png' });
});

test('login view is accessible, also in dark mode and English', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible();
  const logo = page.locator('main img.login-logo');
  await expect(logo).toHaveAttribute('alt', 'Serverinventar');
  await expect(logo).toHaveAttribute('src', /icons\/logo\.svg/);
  expect(await logo.evaluate(img => img.complete && img.naturalWidth > 0)).toBe(true);
  await checkA11y(page, 'login');
  await expect(page.locator('html')).not.toHaveClass(/fancy/); // the login page keeps its plain look
  await page.emulateMedia({ colorScheme: 'dark' });
  await checkA11y(page, 'login dark');
  await page.evaluate(() => localStorage.setItem('si-lang', 'en'));
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Log in' })).toBeVisible();
  await checkA11y(page, 'login en');
});

test('a login link works once and only after the click on the page', async ({ page }) => {
  // the browser has not decided yet: the one offer to allow notifications appears
  await page.context().clearPermissions();
  // (headless browsers differ in their start value and some lack PushManager, so both are set here)
  await page.addInitScript(() => {
    Object.defineProperty(Notification, 'permission', { get: () => 'default' });
    if (!('PushManager' in window)) window.PushManager = function PushManager() {};
  });
  const t0 = Date.now();
  await page.goto('/');
  await page.getByLabel('E-Mail-Adresse').fill('admin@example.com');
  await page.getByRole('button', { name: 'Anmelde-Link senden' }).click();
  const token = await loginLink('admin@example.com', t0);
  await page.goto('/#/login/' + token);
  await checkA11y(page, 'confirm login');
  await page.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
  // after a mail-link login a passkey is offered once per device
  const offer = page.getByRole('dialog', { name: 'Passkey für dieses Gerät speichern?' });
  await expect(offer).toBeVisible();
  await checkA11y(page, 'passkey offer');
  await offer.getByRole('button', { name: 'Nicht jetzt' }).click();
  await expect(offer).toBeHidden();
  // then, only once per account, notifications are offered
  const push = page.getByRole('dialog', { name: 'Mitteilungen erlauben?' });
  await expect(push).toBeVisible();
  await expect(push).toContainText('nur dieses eine Mal');
  await checkA11y(page, 'notification offer');
  await push.getByRole('button', { name: 'Nein, danke' }).click();
  await expect(push).toBeHidden();
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
  await page.waitForTimeout(500);
  await expect(page.getByRole('dialog')).toHaveCount(0); // never asked again
  await menu(page, 'Abmelden', 'button');
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible();
  await page.goto('/#/login/' + token);
  await page.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(page.getByRole('alert')).toContainText('abgelaufen oder wurde schon verwendet');
});

test('guide in the menu is accessible', async ({ page }) => {
  await page.goto('/');
  // skip link: shown on keyboard focus, jumps to the content and stays on the page
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  const skip = page.getByRole('link', { name: 'Zum Inhalt springen' });
  await page.keyboard.press('Shift'); // keyboard use, so the focus is visible
  await skip.focus();
  await expect(skip).toBeInViewport();
  await skip.press('Enter');
  await expect(page.locator('main')).toBeFocused();
  await expect(page.getByRole('heading', { level: 1, name: 'Seite nicht gefunden' })).toHaveCount(0);
  await menu(page, 'Anleitung');
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
  // accordion: one section open at a time, the text right below its heading
  const pBtn = page.getByRole('button', { name: 'Profil und Daten', exact: true });
  const aBtn = page.getByRole('button', { name: 'Anmelden', exact: true });
  const text = page.getByRole('listitem').filter({ hasText: 'Alle deine Daten herunterladen' });
  await expect(pBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(text).toBeHidden();
  await checkA11y(page, 'guide');
  await pBtn.click();
  await expect(pBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(pBtn).toBeFocused();
  await expect(text).toBeVisible();
  await aBtn.press('Enter');
  await expect(aBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(pBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(text).toBeHidden();
  await checkA11y(page, 'guide open');
  await aBtn.click();
  await expect(aBtn).toHaveAttribute('aria-expanded', 'false');
  // about: versions; after an update the app says which version now runs
  await menu(page, 'Über');
  await expect(page.getByRole('heading', { level: 1, name: 'Über Serverinventar' })).toBeVisible();
  await expect(page.getByText('Apache-2.0')).toBeVisible();
  await checkA11y(page, 'about');
  await page.evaluate(() => sessionStorage.setItem('si-updated', '1'));
  await page.reload();
  const upd = page.getByRole('dialog', { name: 'Serverinventar aktualisiert' });
  await expect(upd).toContainText(/wurde auf Version \d+\.\d+\.\d+ aktualisiert/);
  await expect(upd.getByRole('button', { name: 'OK' })).toBeFocused(); // a reaction is expected: the focus is there
  await checkA11y(page, 'updated dialog');
  await upd.getByRole('button', { name: 'OK' }).click();
  await expect(upd).toBeHidden();
  await expect(page.locator('main')).toBeFocused();
  // a new version loaded by hand (F5): the device still knows the older one, so the dialog comes too
  await page.evaluate(() => sessionStorage.setItem('si-updated', '0'));
  await page.reload();
  await page.waitForFunction(() => sessionStorage.getItem('si-updated') === null); // the start has compared the versions; before, it would overwrite the older one below
  await expect(upd).toHaveCount(0); // same version again: nothing
  await page.evaluate(() => localStorage.setItem('si-version', '1'));
  await page.reload();
  await expect(upd).toContainText(/wurde auf Version \d+\.\d+\.\d+ aktualisiert/);
  await upd.getByRole('button', { name: 'OK' }).click();
  await expect(upd).toBeHidden();
  // a tapped notification while the app is open shows its page; foreign addresses are ignored
  const sendOpen = (url) => page.evaluate((u) => navigator.serviceWorker.dispatchEvent(new MessageEvent('message', { data: { type: 'open', url: u } })), url);
  await sendOpen('https://evil.example.com/#/help');
  await expect(page.getByRole('heading', { level: 1, name: 'Über Serverinventar' })).toBeVisible();
  await sendOpen(new URL('/#/help', page.url()).href);
  await expect(page.getByRole('heading', { level: 1, name: 'Anleitung' })).toBeVisible();
});

test('passkey: add, log out, log in with it', async ({ page }) => {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true } });
  await loginByMail(page, 'admin@example.com');
  await menu(page, 'Profil');
  await expect(page.getByRole('heading', { level: 1, name: 'Profil' })).toBeVisible();
  // sections are folded; the heading button opens them and the state stays for the tab
  const section = async (name) => {
    const b = page.getByRole('button', { name, exact: true });
    if (await b.getAttribute('aria-expanded') !== 'true') await b.click();
    await expect(b).toHaveAttribute('aria-expanded', 'true');
  };
  const byMail = page.getByRole('group', { name: 'Critical' }).getByLabel('Per Mail');
  const notifyBtn = page.getByRole('button', { name: 'Mitteilungen', exact: true });
  await expect(notifyBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByLabel('Per Mail').first()).toBeHidden();
  await checkA11y(page, 'profile folded');
  await section('Mitteilungen');
  await expect(byMail).toHaveValue('now');
  await expect(page.getByRole('group', { name: 'Critical' }).getByLabel('Als Mitteilung auf meinen Geräten')).toBeChecked();
  await expect(page.getByRole('heading', { level: 3, name: 'Dieses Gerät' })).toBeVisible(); // its state depends on the browser
  await checkA11y(page, 'profile');
  const saveNotify = async () => {
    const saved = page.waitForResponse(r => r.url().endsWith('/api/v1/me/notice-settings') && r.request().method() === 'PUT');
    await page.locator('form').filter({ has: byMail }).getByRole('button', { name: 'Speichern' }).click();
    expect((await saved).ok()).toBe(true);
  };
  await byMail.selectOption('off');
  await saveNotify();
  await page.reload();
  await expect(byMail).toHaveValue('off');
  await expect(notifyBtn).toHaveAttribute('aria-expanded', 'true'); // still open after the reload
  await byMail.selectOption('now');
  await saveNotify();
  // app view (per device): bar at the bottom, the rest in the menu
  await expect(page.getByRole('navigation', { name: 'Bereiche' })).toBeHidden();
  await section('Ansicht');
  await page.getByLabel('Immer App-Ansicht').check();
  const tabbar = page.getByRole('navigation', { name: 'Bereiche' });
  await expect(tabbar.getByRole('link')).toHaveText(['⌂Übersicht', '🖥Server', '👤Profil', '⚙Verwaltung']);
  await expect(tabbar.getByRole('link', { name: 'Profil' })).toHaveAttribute('aria-current', 'page');
  await checkA11y(page, 'app view');
  await tabbar.getByRole('link', { name: 'Verwaltung' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Verwaltung' })).toBeVisible();
  await page.locator('main').getByRole('link', { name: 'Gruppen' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Gruppen' })).toBeVisible();
  await expect(tabbar.getByRole('link', { name: 'Verwaltung' })).toHaveAttribute('aria-current', 'true'); // the area of the page
  await checkA11y(page, 'app view administration');
  await page.getByRole('button', { name: 'Menü' }).click();
  await expect(page.locator('#nav').getByRole('link', { name: 'Gruppen' })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('#nav').getByRole('link', { name: 'Profil' })).toBeHidden();
  await page.keyboard.press('Escape');
  await tabbar.getByRole('link', { name: 'Profil' }).click();
  await page.getByLabel('Automatisch').check();
  await expect(tabbar).toBeHidden();
  // time zone: times in forms and texts follow the chosen zone, also across a change to summer time
  await section('Deine Angaben');
  const zoneSel = page.getByLabel('Zeitzone');
  await expect(zoneSel).toHaveValue('');
  const saveData = async () => {
    const saved = page.waitForResponse(r => r.url().endsWith('/api/v1/me') && r.request().method() === 'PUT');
    await page.locator('form').filter({ has: zoneSel }).getByRole('button', { name: 'Speichern' }).click();
    expect((await saved).ok()).toBe(true);
  };
  await zoneSel.selectOption('America/New_York');
  await saveData();
  await expect(page.getByLabel('Zeitzone')).toHaveValue('America/New_York');
  await checkA11y(page, 'profile time zone');
  const conv = await page.evaluate(async () => {
    const m = await import(document.querySelector('script[type=module]').src.replace(/app\.js.*$/, 'i18n.js'));
    m.setZone('America/New_York');
    return [m.fromZoneInput('2027-01-15T07:00'), m.fromZoneInput('2027-03-14T12:00'), m.toZoneInput('2027-07-01T12:00:00Z'), m.fromZoneInput('')];
  });
  expect(conv).toEqual(['2027-01-15T12:00:00.000Z', '2027-03-14T16:00:00.000Z', '2027-07-01T08:00', null]);
  await zoneSel.selectOption('');
  await saveData();
  await expect(page.getByLabel('Zeitzone')).toHaveValue('');
  await section('Meine Daten');
  const dl = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Meine Daten herunterladen' }).click();
  const data = JSON.parse(await (await (await dl).createReadStream()).toArray().then(c => Buffer.concat(c).toString('utf8')));
  expect(data.account.email).toBe('admin@example.com');
  await section('Konto löschen');
  await page.getByRole('button', { name: 'Konto endgültig löschen' }).click();
  const delDlg = page.getByRole('dialog', { name: 'Konto löschen' });
  await checkA11y(page, 'delete account dialog');
  await delDlg.getByLabel(/Deine E-Mail-Adresse/).fill('jemand@example.com');
  await delDlg.getByRole('button', { name: 'Konto endgültig löschen' }).click();
  await expect(delDlg.getByText('stimmt nicht mit deinem Konto überein')).toBeVisible();
  await delDlg.getByRole('button', { name: 'Abbrechen' }).click();
  await expect(delDlg).toBeHidden();
  await section('Passkeys');
  await page.getByLabel('Name für den Passkey').fill('Testgerät');
  await page.getByRole('button', { name: 'Passkey anlegen' }).click();
  await expect(page.getByText(/^Testgerät – angelegt am/)).toBeVisible();
  await menu(page, 'Abmelden', 'button');
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible();
  await page.getByRole('button', { name: 'Mit Passkey anmelden' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();

  // a role gives access: with an older login the app asks to confirm first
  await menu(page, 'Rollen');
  const roleDlg = page.getByRole('dialog', { name: 'Rolle anlegen' });
  const confirm = page.getByRole('dialog', { name: 'Bitte bestätigen' });
  ageLogins();
  await page.getByRole('button', { name: 'Rolle anlegen' }).click();
  await roleDlg.getByLabel('Name der Rolle').fill('Revision');
  await roleDlg.getByRole('checkbox', { name: /Änderungsprotokoll/ }).check();
  await checkA11y(page, 'role dialog');
  await roleDlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(confirm).toBeVisible();
  await checkA11y(page, 'confirm dialog');
  await confirm.getByRole('button', { name: 'Abbrechen' }).click();
  await expect(roleDlg.getByRole('alert')).toContainText('bestätigen, dass du es bist');
  await expect(roleDlg.getByLabel('Name der Rolle')).toHaveValue('Revision'); // nothing typed gets lost
  await roleDlg.getByRole('button', { name: 'Speichern' }).click();
  await confirm.getByRole('button', { name: 'Mit Passkey bestätigen' }).click();
  await expect(confirm).toBeHidden();
  await expect(roleDlg).toBeHidden();
  const roleRow = page.getByRole('row', { name: /Revision/ });
  await expect(roleRow).toContainText('Änderungsprotokoll');
  await checkA11y(page, 'roles');
  // change it: the login is fresh now, so nothing is asked again
  await roleRow.getByRole('button', { name: 'Bearbeiten' }).click();
  const editRole = page.getByRole('dialog', { name: 'Rolle „Revision“' });
  await expect(editRole.getByRole('checkbox', { name: /Änderungsprotokoll/ })).toBeChecked();
  await editRole.getByLabel('Name der Rolle').fill('Revision extern');
  await editRole.getByRole('button', { name: 'Speichern' }).click();
  await expect(editRole).toBeHidden();
  await expect(roleRow).toContainText('Revision extern');
  // the same with a mail link in another tab; continuing too early says so
  ageLogins();
  await roleRow.getByRole('button', { name: 'Löschen' }).click();
  await page.getByRole('dialog', { name: 'Rolle löschen?' }).getByRole('button', { name: 'Löschen' }).click();
  const t0 = Date.now();
  await confirm.getByRole('button', { name: 'Link per Mail schicken' }).click();
  await expect(confirm.getByRole('status')).toContainText('Der Link ist unterwegs');
  await confirm.getByRole('button', { name: 'Ich habe bestätigt, weiter' }).click();
  await expect(confirm.getByRole('alert')).toContainText('noch nicht angekommen');
  const token = await loginLink('admin@example.com', t0);
  const tab = await page.context().newPage();
  await tab.goto('/#/login/' + token);
  await tab.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(tab.getByRole('heading', { level: 1, name: 'Bestätigt' })).toBeVisible();
  await checkA11y(tab, 'confirmed');
  await tab.close();
  await confirm.getByRole('button', { name: 'Ich habe bestätigt, weiter' }).click();
  await expect(confirm).toBeHidden();
  await expect(roleRow).toHaveCount(0);
  // passkeys and keys: create, show once, delete
  await menu(page, 'Profil');
  await section('API-Schlüssel');
  await page.getByLabel('Name des Schlüssels').fill('Skript');
  await page.getByRole('button', { name: 'Schlüssel erzeugen' }).click();
  const keyDlg = page.getByRole('dialog', { name: 'Schlüssel erzeugt' });
  await expect(keyDlg.getByLabel('Schlüssel')).toHaveValue(/^si_/);
  await checkA11y(page, 'api key dialog');
  await keyDlg.getByRole('button', { name: 'Schließen' }).click();
  await page.getByRole('button', { name: 'Löschen Skript' }).click();
  await page.getByRole('dialog', { name: 'API-Schlüssel löschen?' }).getByRole('button', { name: 'Löschen' }).click();
  await expect(page.getByRole('button', { name: 'Löschen Skript' })).toHaveCount(0);
  await section('Passkeys');
  await page.getByRole('button', { name: 'Löschen Testgerät' }).click();
  await page.getByRole('dialog', { name: 'Passkey löschen?' }).getByRole('button', { name: 'Löschen' }).click();
  await expect(page.getByRole('button', { name: 'Löschen Testgerät' })).toHaveCount(0);
  await section('Auf allen Geräten abmelden');
  await page.getByRole('button', { name: 'Überall abmelden' }).click();
  await page.getByRole('dialog', { name: 'Auf allen Geräten abmelden' }).getByRole('button', { name: 'Überall abmelden' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible();
});

test('admin creates a group and a user', async ({ page, browser }) => {
  await loginByMail(page, 'admin@example.com');
  // main menu: closed side drawer, keyboard operable
  const menuBtn = page.getByRole('button', { name: 'Menü', exact: true });
  await expect(menuBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('#nav')).toBeHidden();
  await page.keyboard.press('Control+m');
  await expect(page.getByRole('dialog', { name: 'Serverinventar' })).toBeVisible();
  await expect(menuBtn).toHaveAttribute('aria-expanded', 'true');
  await expect(page.getByRole('link', { name: 'Übersicht' })).toBeFocused();
  // "Verwaltung" opens its pages
  const adminBtn = page.getByRole('navigation', { name: 'Hauptmenü' }).getByRole('button', { name: 'Verwaltung' });
  await expect(adminBtn).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('#nav').getByRole('link', { name: 'Benutzer' })).toBeHidden();
  await adminBtn.click();
  await expect(adminBtn).toHaveAttribute('aria-expanded', 'true');
  const areas = ['Benutzer', 'Gruppen', 'Rollen', 'Vorgaben für Menü und Startseite', 'Anmeldung', 'Verzeichnis (LDAP)', 'Identitätsanbieter (SCIM)', 'Angemeldet bleiben', 'Aussehen', 'Mailvorlagen', 'Mitteilungen', 'Aufbewahrung', 'Datenschutz', 'Prüfung von Sicherungen', 'Protokoll'];
  await expect(page.locator('#nav-admin a')).toHaveText(['Alle Bereiche', ...areas]);
  await checkA11y(page, 'menu');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'Serverinventar' })).toBeHidden();
  await expect(menuBtn).toBeFocused();
  await menu(page, 'Alle Bereiche');
  await expect(page.getByRole('heading', { level: 1, name: 'Verwaltung' })).toBeVisible();
  await expect(page.locator('main .cards a')).toHaveText(areas);
  await checkA11y(page, 'administration');
  await page.goto('/#/admin/quatsch');
  await expect(page.getByRole('heading', { level: 1, name: 'Seite nicht gefunden' })).toBeVisible();
  await menu(page, 'Gruppen');
  await expect(page.getByText('Es gibt noch keine Gruppen.')).toBeVisible();
  await page.getByRole('button', { name: 'Gruppe anlegen' }).click();
  const dlg = page.getByRole('dialog');
  await dlg.getByLabel('Name der Gruppe').fill('Technik');
  await checkA11y(page, 'group dialog');
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByRole('row', { name: /Technik/ })).toBeVisible();
  await page.getByLabel('Gruppen filtern').fill('gibt es nicht');
  await expect(page.getByRole('row', { name: /Technik/ })).toBeHidden();
  await expect(page.getByText('0 Treffer')).toBeAttached();
  await page.getByLabel('Gruppen filtern').fill('tech');
  await expect(page.getByRole('row', { name: /Technik/ })).toBeVisible();
  await checkA11y(page, 'groups');
  // change and delete a group
  await page.getByLabel('Gruppen filtern').fill('');
  await page.getByRole('button', { name: 'Gruppe anlegen' }).click();
  await dlg.getByLabel('Name der Gruppe').fill('Probe');
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  const probe = page.getByRole('row', { name: /Probe/ });
  await probe.getByRole('button', { name: 'Bearbeiten' }).click();
  await dlg.getByLabel('Name der Gruppe').fill('Probe neu');
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(probe).toContainText('Probe neu');
  await probe.getByRole('button', { name: 'Löschen' }).click();
  await dlg.getByRole('button', { name: 'Löschen' }).click();
  await expect(probe).toHaveCount(0);
  await menu(page, 'Benutzer');
  await page.getByRole('button', { name: 'Benutzer anlegen' }).click();
  await dlg.getByLabel('E-Mail-Adresse').fill('bea@example.com');
  await dlg.getByLabel('Name', { exact: true }).fill('Bea');
  await dlg.getByLabel('Benutzername (freiwillig)').fill('bea.b');
  await dlg.getByLabel('Technik').check();
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  const beaRow = page.getByRole('row', { name: /bea@example.com/ });
  await expect(beaRow).toContainText('Benutzername: bea.b');
  await expect(beaRow).toContainText('Noch nicht bestätigt');
  await expect(beaRow.getByRole('button', { name: 'Willkommensmail erneut senden bea@example.com' })).toBeVisible();
  await checkA11y(page, 'users');
  await beaRow.getByRole('button', { name: 'Willkommensmail' }).click();
  await expect(page.locator('#live')).toContainText('Willkommensmail an bea@example.com gesendet');
  await beaRow.getByRole('button', { name: 'Bearbeiten' }).click();
  await expect(dlg.getByLabel('Technik')).toBeChecked();
  await dlg.getByLabel('Name', { exact: true }).fill('Bea Berger');
  await checkA11y(page, 'user dialog');
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(beaRow).toContainText('Bea Berger');
  // retention and how long logins last
  await menu(page, 'Aufbewahrung');
  const logDays = page.getByLabel('Änderungsprotokoll (Tage)');
  await logDays.fill('5');
  await page.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByText('Protokoll 30 bis 3650')).toBeVisible();
  await logDays.fill('365');
  await page.getByLabel('Papierkorb: gelöschte Server (Tage)').fill('60');
  await page.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByText('Protokoll 30 bis 3650')).toBeHidden();
  await checkA11y(page, 'retention');
  await menu(page, 'Angemeldet bleiben');
  await expect(page.getByLabel('Nach Anmeldung mit Passkey (Tage)')).toHaveValue('30');
  await page.getByLabel('Nach Anmeldung per Mail-Link (Tage)').fill('3');
  await saves(page, '/session-days', () => page.getByRole('button', { name: 'Speichern' }).click());
  await expect(page.locator('#live')).toContainText('Gespeichert');
  await page.reload();
  await expect(page.getByLabel('Nach Anmeldung per Mail-Link (Tage)')).toHaveValue('3');
  await checkA11y(page, 'session days');
  // notifications: default urgency for all devices
  await menu(page, 'Mitteilungen');
  const urgency = page.getByLabel('Standard-Dringlichkeit für alle Geräte');
  await expect(urgency).toHaveValue('high');
  await urgency.selectOption('normal');
  await page.locator('form').filter({ has: urgency }).getByRole('button', { name: 'Speichern' }).click();
  await expect(page.locator('#live')).toContainText('Gespeichert');
  await urgency.selectOption('high');
  await saves(page, '/push-urgency', () => page.locator('form').filter({ has: urgency }).getByRole('button', { name: 'Speichern' }).click());
  await checkA11y(page, 'notifications');
  // appearance: name and colours (contrast checked), logo upload and removal
  await menu(page, 'Aussehen');
  await page.getByLabel('Akzentfarbe hell').fill('#ffff00');
  const brandForm = page.locator('form').filter({ has: page.getByLabel('Name der Seite') });
  await brandForm.getByRole('button', { name: 'Speichern' }).click();
  await expect(brandForm.getByRole('alert')).toContainText('zu wenig Kontrast');
  await page.getByLabel('Name der Seite').fill('Rechenzentrum');
  await page.getByLabel('Akzentfarbe hell').fill('#005a32');
  await brandForm.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.locator('header .brand-name')).toHaveText('Rechenzentrum');
  await expect(page).toHaveTitle(/– Rechenzentrum$/);
  await expect.poll(() => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--accent').trim())).toBe('#005a32');
  await page.getByLabel('Logo', { exact: true }).setInputFiles('web/public/icons/icon-192.png');
  await page.getByLabel('Akzentfarbe dunkel').fill('#a9a3ff'); // typed, not saved: the logo must not throw it away
  // stored, but the page could not be read again: it counts as saved
  await page.route('**/api/v1/site', r => r.fulfill({ status: 500, json: {} }), { times: 1 });
  await page.getByRole('button', { name: 'Logo hochladen' }).click();
  await expect(page.getByLabel('Logo', { exact: true })).toHaveValue('');
  await page.getByLabel('Logo', { exact: true }).setInputFiles('web/public/icons/icon-192.png');
  await page.getByRole('button', { name: 'Logo hochladen' }).click();
  await expect(page.locator('header .brand-logo')).toHaveAttribute('src', /^logo\.png\?v=2$/);
  await checkA11y(page, 'admin appearance');
  await page.getByRole('button', { name: 'Logo entfernen' }).click();
  await dlg.getByRole('button', { name: 'Löschen' }).click();
  await expect(page.locator('header .brand-logo')).toHaveAttribute('src', /icons\/icon\.svg/);
  await expect(page.getByRole('button', { name: 'Logo entfernen' })).toHaveCount(0);
  await expect(page.getByLabel('Akzentfarbe dunkel')).toHaveValue('#a9a3ff');
  await page.getByLabel('Akzentfarbe dunkel').fill('');
  await page.getByLabel('Name der Seite').fill('');
  await page.getByLabel('Akzentfarbe hell').fill('');
  await page.locator('form').filter({ has: page.getByLabel('Name der Seite') }).getByRole('button', { name: 'Speichern' }).click();
  await expect(page.locator('header .brand-name')).toHaveText('Serverinventar');
  // mail templates: wrong placeholders are refused, a change can be reset
  await menu(page, 'Mailvorlagen');
  const mailRow = page.getByRole('row', { name: /Willkommen \(neues Konto\) \(Deutsch\)/ });
  await expect(mailRow).toContainText('Standard');
  await mailRow.getByRole('button', { name: 'Bearbeiten' }).click();
  await dlg.getByLabel('Text').fill('Hallo {{owner}}');
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(dlg.getByRole('alert')).toContainText('Unbekannter Platzhalter');
  await checkA11y(page, 'mail template dialog');
  await dlg.getByRole('button', { name: 'Standardtext einfügen' }).click();
  await dlg.getByLabel('Betreff').fill('Willkommen bei ');
  await dlg.getByLabel('Platzhalter', { exact: true }).selectOption('site');
  await dlg.getByRole('button', { name: 'Platzhalter einfügen' }).click();
  await expect(dlg.getByLabel('Betreff')).toHaveValue('Willkommen bei {{site}}');
  await expect(dlg.getByLabel('Betreff')).toBeFocused();
  await dlg.getByRole('button', { name: 'Speichern' }).click();
  await expect(mailRow).toContainText('Angepasst');
  await expect(mailRow).toContainText('Willkommen bei {{site}}');
  await mailRow.getByRole('button', { name: 'Auf Standard zurücksetzen' }).click();
  await dlg.getByRole('button', { name: 'Auf Standard zurücksetzen' }).click();
  await expect(mailRow).toContainText('Standard');
  await expect(mailRow).not.toContainText('Angepasst');
  // login settings: OpenID Connect (tests/e2e/fakeidp on another site) and login through a proxy
  await menu(page, 'Anmeldung');
  const ls = page.locator('form').filter({ has: page.getByLabel('Anmeldung über OpenID Connect einschalten') });
  await expect(page.getByLabel('Konten finden über')).toHaveValue('email'); // by mail address unless chosen otherwise
  await expect(page.getByLabel('Die Kopfzeile enthält')).toHaveValue('email');
  await ls.getByLabel('Passkey-Knopf (Deutsch)').fill('Mit Fingerabdruck anmelden');
  await ls.getByLabel('Anmeldung über OpenID Connect einschalten').check();
  await ls.getByLabel('Text des Knopfs (Deutsch)').fill('Mit Firmenkonto anmelden');
  await ls.getByRole('button', { name: 'Speichern' }).click();
  await expect(ls.getByRole('alert')).toContainText('braucht es die Adresse des Anbieters');
  await ls.getByLabel('Adresse des Anbieters (Issuer)').fill('http://127.0.0.1:8092');
  await ls.getByLabel('Client-ID').fill('serverinventory');
  await ls.getByLabel('Client-Secret').fill('e2e-secret');
  await ls.getByLabel('Neue Personen über OpenID Connect').selectOption('user');
  await ls.getByLabel('Claim mit den Gruppen').fill('groups');
  await ls.getByLabel('Beim Abmelden auch beim Anbieter abmelden').check();
  await ls.getByLabel('Anmeldung über den Proxy einschalten').check();
  await ls.getByLabel('IP-Adressen oder Netze des Proxys').fill('127.0.0.1, ::1');
  await ls.getByLabel('Neue Personen über den Proxy').selectOption('user');
  await ls.getByRole('button', { name: 'Speichern' }).click();
  await expect(ls.getByLabel('Client-Secret')).toHaveValue(''); // emptied after saving
  await page.reload();
  await expect(ls.getByText('Ist gespeichert. Leer lassen, um es zu behalten.')).toBeVisible();
  await checkA11y(page, 'admin login settings');
  const sso = await newPage(browser);
  await sso.goto('/');
  await expect(sso.getByRole('button', { name: 'Mit Firmenkonto anmelden' })).toBeVisible();
  await checkA11y(sso, 'login with single sign-on');
  await sso.getByRole('button', { name: 'Mit Firmenkonto anmelden' }).click();
  await expect(sso.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
  await menu(sso, 'Profil');
  await expect(sso.getByText('Angemeldet als oidc@example.com')).toBeAttached(); // in a folded part
  // single logout: through the provider back to the login page
  await menu(sso, 'Abmelden', 'button');
  await expect(sso.getByRole('button', { name: 'Mit Firmenkonto anmelden' })).toBeVisible();
  expect(await sso.evaluate(async () => (await (await fetch('api/v1/me')).json()).user)).toBeNull();
  await sso.context().close(); // a page left open would be shown as the page of a later test that fails
  // behind the proxy: logged in at once, without any right
  const behind = await (await track(await browser.newContext({ locale: 'de-AT', extraHTTPHeaders: { 'Remote-User': 'proxy@example.com' } }))).newPage();
  await behind.goto('/');
  await expect(behind.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
  expect(await behind.evaluate(async () => (await fetch('api/v1/me')).json())).toMatchObject({ user: { email: 'proxy@example.com' }, perms: [], admin: false });
  await behind.goto('/#/admin/users');
  await expect(behind.getByRole('alert')).toContainText('fehlt dir das Recht');
  await behind.context().close();
  // switch both off again: the other tests see the plain login page
  await menu(page, 'Gruppen');
  await expect(page.getByRole('rowheader', { name: 'E2E-Gruppe (von OpenID Connect)' })).toBeVisible(); // group from the claim
  await menu(page, 'Anmeldung');
  await ls.getByLabel('Anmeldung über OpenID Connect einschalten').uncheck();
  await ls.getByLabel('Anmeldung über den Proxy einschalten').uncheck();
  await ls.getByRole('button', { name: 'Speichern' }).click();
  await expect(ls.getByRole('alert')).toBeHidden();
  const plain = await newPage(browser);
  await plain.goto('/');
  await expect(plain.getByRole('button', { name: 'Anmelde-Link senden' })).toBeVisible();
  await expect(plain.getByRole('button', { name: 'Mit Firmenkonto anmelden' })).toHaveCount(0);
  await expect(plain.getByRole('button', { name: 'Mit Fingerabdruck anmelden' })).toBeVisible();
  await plain.context().close();
  // directory (LDAP): no server in the browser tests, so preview and run fail visibly
  await menu(page, 'Verzeichnis (LDAP)');
  const dir = page.locator('form').filter({ has: page.getByLabel('Adresse des Verzeichnisses') });
  await expect(page.getByText('Noch keine Läufe.')).toBeVisible();
  await dir.getByLabel('Adresse des Verzeichnisses').fill('ldap://ldap.example.com');
  await dir.getByLabel('Basis-DN der Personen').fill('dc=example,dc=com');
  await dir.getByRole('button', { name: 'Speichern' }).click();
  await expect(dir.getByRole('alert')).toContainText('Unverschlüsselt (ldap:// ohne StartTLS) nur zum eigenen Rechner');
  await dir.getByLabel('Adresse des Verzeichnisses').fill('ldaps://127.0.0.1:9');
  await dir.getByRole('button', { name: 'Vorschau (ändert nichts)' }).click();
  await expect(page.getByRole('status').getByText('Fehlgeschlagen. Das Verzeichnis ist nicht erreichbar')).toBeVisible();
  await dir.getByRole('button', { name: 'Jetzt abgleichen' }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'Fehlgeschlagen.' })).toHaveCount(2); // the preview is recorded too
  await checkA11y(page, 'admin directory');
  // SCIM: switch it on, make a token, and the identity provider brings a person and a group
  await menu(page, 'Identitätsanbieter (SCIM)');
  await expect(page.getByText('Der Anbieter hat sich noch nicht gemeldet.')).toBeVisible();
  await page.getByLabel('SCIM einschalten').check();
  await saves(page, '/scim', () => page.getByRole('button', { name: 'Speichern' }).click());
  await page.getByRole('button', { name: 'Neuer Token' }).click();
  const tokenDlg = page.getByRole('dialog', { name: 'Neuer Token' });
  await tokenDlg.getByRole('button', { name: 'Token erzeugen' }).click();
  await expect(tokenDlg.getByRole('alert')).toBeVisible(); // it needs a name
  await tokenDlg.getByLabel('Name des Tokens').fill('Entra ID');
  await expect(tokenDlg.getByLabel('Gültigkeit')).toHaveValue('365');
  await checkA11y(page, 'new SCIM token');
  await tokenDlg.getByRole('button', { name: 'Token erzeugen' }).click();
  const made = page.getByRole('dialog', { name: 'Token erzeugt' });
  await expect(made.getByLabel('Token', { exact: true })).toBeFocused();
  await checkA11y(page, 'SCIM token');
  const scimToken = await made.getByLabel('Token', { exact: true }).inputValue();
  const scimURL = new URL(await made.getByLabel('Adresse (Basis-URL)').inputValue()).pathname;
  await made.getByRole('button', { name: 'Schließen' }).click();
  const provision = async (kind, data) => {
    const res = await page.request.post(`${scimURL}/${kind}`, { headers: { Authorization: `Bearer ${scimToken}`, 'Content-Type': 'application/scim+json' }, data });
    expect(res.status()).toBe(201);
    return (await res.json()).id;
  };
  const scimPerson = await provision('Users', { userName: 'clara@example.com', displayName: 'Clara Celan' });
  await provision('Groups', { displayName: 'Betrieb', members: [{ value: scimPerson }] });
  await page.reload();
  await expect(page.getByText(/Vom Anbieter: Personen: 1, Gruppen: 1\. Letzte Anfrage:/)).toBeVisible();
  await expect(page.getByRole('row', { name: /Entra ID/ })).toBeVisible();
  await checkA11y(page, 'admin SCIM');
  await menu(page, 'Gruppen');
  const provided = page.getByRole('row', { name: /Betrieb \(vom Identitätsanbieter\)/ });
  await expect(provided.getByRole('button', { name: 'Löschen' })).toHaveCount(0);
  await provided.getByRole('button', { name: 'Bearbeiten' }).click();
  await expect(page.getByRole('dialog').getByLabel('Name der Gruppe')).toHaveAttribute('readonly', '');
  await page.getByRole('dialog').getByRole('button', { name: 'Abbrechen' }).click();
  await menu(page, 'Identitätsanbieter (SCIM)');
  await page.getByRole('row', { name: /Entra ID/ }).getByRole('button', { name: 'Löschen' }).click();
  await page.getByRole('dialog', { name: 'Token löschen?' }).getByRole('button', { name: 'Löschen' }).click();
  await expect(page.getByText('Noch keine Token.')).toBeVisible();
  expect((await page.request.get(`${scimURL}/Users`, { headers: { Authorization: `Bearer ${scimToken}` } })).status()).toBe(401);
  // change log: loaded only on request, filtered, with details of what changed, and as CSV
  await menu(page, 'Protokoll');
  const changes = page.getByRole('heading', { level: 2, name: 'Änderungen' }).locator('xpath=..'); // its own section
  await expect(changes.getByRole('table')).toHaveCount(0);
  await changes.getByLabel('Bereich').selectOption({ label: 'Mitteilungen' });
  await changes.getByRole('button', { name: 'Anzeigen' }).click();
  await expect(changes.getByRole('rowheader', { name: 'Standard-Dringlichkeit gespeichert' })).toHaveCount(2);
  await expect(changes.getByRole('rowheader').filter({ hasNotText: 'Standard-Dringlichkeit gespeichert' })).toHaveCount(0);
  const details = changes.getByRole('button', { name: /^Details zu Standard-Dringlichkeit gespeichert/ }).first(); // newest: normal -> high
  await expect(details).toHaveAttribute('aria-expanded', 'false');
  await details.click();
  await expect(details).toHaveAttribute('aria-expanded', 'true');
  await expect(changes.getByRole('row', { name: 'urgency normal high' })).toBeVisible();
  await checkA11y(page, 'admin change log');
  const csvDl = page.waitForEvent('download');
  await changes.getByRole('button', { name: 'Als CSV exportieren' }).click();
  expect((await csvDl).suggestedFilename()).toBe('serverinventar-protokoll.csv');
  await changes.getByLabel('Bereich').selectOption({ label: 'Protokoll angesehen' });
  await changes.getByRole('button', { name: 'Anzeigen' }).click();
  await expect(changes.getByRole('rowheader', { name: 'Protokoll exportiert' })).toBeVisible(); // looking is recorded
  await changes.getByLabel('Von (Datum)').fill('2999-01-01');
  await changes.getByRole('button', { name: 'Anzeigen' }).click();
  await expect(changes.getByRole('status')).toHaveText('Keine Einträge für diese Auswahl.'); // read out
  await expect(changes.getByRole('table')).toHaveCount(0);
  // sent mails: recipient and subject only
  const sent = page.getByRole('heading', { level: 2, name: 'Gesendete Mails' }).locator('xpath=..');
  await sent.getByLabel('Suchen (Empfänger oder Betreff)').fill('bea@example.com');
  await sent.getByRole('button', { name: 'Anzeigen' }).click();
  await expect(sent.getByRole('cell', { name: 'bea@example.com' }).first()).toBeVisible();
  await checkA11y(page, 'admin sent mails');
});

test('small screens: no horizontal scrolling (WCAG 1.4.10 reflow)', async ({ page }) => {
  await fakePushService(page);
  await page.setViewportSize({ width: 320, height: 640 });
  // first login with the link from the welcome mail (admin test); per address only 5 links per hour (also in tests)
  const welcome = await loginLink('bea@example.com');
  await page.goto('/');
  await page.evaluate(() => localStorage.setItem('si-pk-asked', '1'));
  await page.goto('/#/login/' + welcome);
  await page.getByRole('button', { name: 'Anmelden', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
  await page.getByRole('dialog', { name: 'Mitteilungen erlauben?' }).getByRole('button', { name: 'Nein, danke' }).click();
  // no role: no administration in the menu
  await page.getByRole('button', { name: 'Menü' }).click();
  await expect(page.getByRole('navigation', { name: 'Hauptmenü' }).getByRole('button', { name: 'Verwaltung' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  const noOverflow = async (name, opened = true) => {
    if (opened) await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
    expect(overflow, `horizontal scrolling on ${name}`).toBe(false);
  };
  for (const name of ['Profil', 'Anleitung', 'Über', 'Übersicht']) { await menu(page, name); await noOverflow(name); }
  // notifications on this device: switch on, choose how urgent, switch off
  await menu(page, 'Profil');
  await page.getByRole('button', { name: 'Mitteilungen', exact: true }).click();
  await page.getByRole('button', { name: 'Mitteilungen erlauben' }).click();
  await expect(page.getByText('Dieses Gerät bekommt Mitteilungen.')).toBeVisible();
  await page.getByLabel('Dringlichkeit auf diesem Gerät').selectOption('normal');
  await saves(page, '/me/push/urgency', () => page.locator('form').filter({ has: page.getByLabel('Dringlichkeit auf diesem Gerät') }).getByRole('button', { name: 'Speichern' }).click());
  await expect(page.locator('#live')).toContainText('Gespeichert');
  await checkA11y(page, 'profile with notifications on a small screen');
  await noOverflow('Profil (Mitteilungen)', false);
  await page.reload();
  await expect(page.getByLabel('Dringlichkeit auf diesem Gerät')).toHaveValue('normal'); // kept on the server
  await page.getByRole('button', { name: 'Mitteilungen auf diesem Gerät ausschalten' }).click();
  await expect(page.getByText('Dieses Gerät bekommt keine Mitteilungen.')).toBeVisible();
  // delete the own account: logged out, and the address no longer gets a login link
  await page.getByRole('button', { name: 'Konto löschen', exact: true }).click();
  await page.getByRole('button', { name: 'Konto endgültig löschen' }).click();
  const delDlg = page.getByRole('dialog', { name: 'Konto löschen' });
  await delDlg.getByLabel(/Deine E-Mail-Adresse/).fill('bea@example.com');
  await delDlg.getByRole('button', { name: 'Konto endgültig löschen' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible();
  // every page of the administration
  await loginByMail(page, 'admin@example.com');
  for (const id of ['', '/users', '/groups', '/roles', '/login', '/directory', '/scim', '/session', '/branding', '/mail', '/push', '/retention', '/privacy', '/audit']) {
    await page.goto(`/#/admin${id}`);
    await expect(page.getByRole('heading', { level: 1 })).not.toHaveText(/Übersicht|gefunden/);
    await noOverflow(`admin${id}`);
  }
});
