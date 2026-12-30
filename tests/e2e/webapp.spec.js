// The app view, as in the installed app: every area with the keyboard, without a connection, in forced colours.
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
  await context.setOffline(false);
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(page.getByRole('heading', { level: 1, name: 'Übersicht' })).toBeVisible();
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
