// What puts the inventory together: groups, charts, updates, changes, expiry calendar, history, search.
import { readFileSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { checkA11y, loginByCommand, menu, sql, track, writeRequests } from './helpers.js';

const h1 = (page, name) => expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
const count = (page, text) => expect(page.locator('main > .count')).toHaveText(text);
const dialog = (page) => page.locator('dialog[open]');
const top = (page) => page.evaluate(() => scrollTo(0, 0));

/** Downloads with a button and returns the lines. */
async function csv(page, name) {
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Als CSV exportieren' }).click();
  const f = await file;
  expect(f.suggestedFilename()).toBe(name);
  return readFileSync(await f.path(), 'utf8').replace('\ufeff', '').trim().split(/\r?\n/);
}

test.beforeEach(({ context }) => { track(context); });
test.afterAll(() => writeRequests());

test.beforeAll(() => {
  if (sql("SELECT count(*) FROM networks WHERE name='Schau'") !== '0') return; // after a failure this runs again
  // twelve servers in a network of their own: four with Linux 1, 2 and 3
  sql(`INSERT INTO networks (name, cidr) VALUES ('Schau', '198.18.0.0/24');
    INSERT INTO contacts (kind, name, email) VALUES ('person', 'Vera Schau', 'vera@example.com');
    INSERT INTO hosts (name, address, ip) SELECT 'schau' || n, 'schau' || n || '.example.com', '198.18.0.0'::inet + n FROM generate_series(1, 12) n;
    CREATE TEMP TABLE v AS SELECT id, substr(name::text, 6)::int AS n FROM hosts WHERE name::text LIKE 'schau%';
    INSERT INTO product_releases (product, release, position, ended, ends_on, latest) VALUES ('schau', '1', 1, false, current_date - 5, '1.9'), ('schau', '2', 2, false, current_date + 20, '2.9'), ('schau', '3', 3, false, current_date + 900, '3.9');
    UPDATE host_checks k SET os='Schau Linux ' || n % 3 + 1, os_product='schau', os_version=(n % 3 + 1)::text, updates=n % 3, security=CASE WHEN n % 3 = 2 THEN 1 ELSE 0 END FROM v WHERE v.id=k.host_id;
    INSERT INTO host_updates (host_id, name, installed, available, kind, since) SELECT id, 'schaupaket' || x, '1.0', '1.1', CASE WHEN x = 2 THEN 'security' ELSE 'normal' END, now() - interval '3 days' FROM v, generate_series(1, 2) x WHERE x <= n % 3;
    INSERT INTO host_changes (host_id, module, field, old, new) SELECT id, 'system', 'kernel', to_jsonb('6.1.' || x), to_jsonb('6.1.' || x + 1) FROM v, generate_series(1, 5) x;
    INSERT INTO sites (host_id, server, name, kind, version, tls, cert_until) SELECT id, 'nginx', 'www.schau' || n || '.example.com', CASE WHEN n % 2 = 0 THEN 'wordpress' ELSE 'php' END, '6.' || n % 3, true, now() + n * interval '1 day' FROM v;
    INSERT INTO apps (host_id, name, version, source, product) SELECT id, 'Schau-DB', n % 3 + 1 || '.2', 'other', 'schau' FROM v;
    INSERT INTO containers (host_id, engine, name, number, state, image) SELECT id, 'docker', 'schaudienst', 'abc' || n, 'running', 'example.com/schau:1' FROM v;
    DELETE FROM level_history WHERE host_id IN (SELECT id FROM v);
    INSERT INTO level_history (host_id, from_at, until_at, level) SELECT id, now() - interval '20 days', now() - interval '10 days', 3 FROM v WHERE n <= 4 UNION ALL SELECT id, now() - CASE WHEN n <= 4 THEN 10 ELSE 20 END * interval '1 day', NULL, 0 FROM v;`);
});

test('lists: groups, chart, columns, several at once, table to take along', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Server');
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau (198.18.0.0/24)' });
  await count(page, '12 Server');
  await expect(page.getByRole('row', { name: /schau2 / })).toContainText('davon für die Sicherheit: 1');
  await page.getByRole('combobox', { name: 'Fehlende Updates' }).selectOption({ label: 'keine' });
  await count(page, '4 Server');
  await page.getByRole('combobox', { name: 'Fehlende Updates' }).selectOption('');
  await page.getByRole('combobox', { name: 'Support des Betriebssystems' }).selectOption('ended');
  await count(page, '4 Server');
  await page.getByRole('combobox', { name: 'Support des Betriebssystems' }).selectOption('');

  // groups by keyboard: each says how many it has, and loads when it is opened
  await page.getByText('Darstellung und Spalten').click();
  await expect(page.getByLabel('Gruppieren nach').locator('option', { hasText: 'Netz' })).toHaveCount(0); // it is filtered by it already
  await page.getByLabel('Gruppieren nach').selectOption('os');
  const group = page.getByRole('button', { name: 'Schau Linux 2 (4)' });
  await expect(group).toHaveAttribute('aria-expanded', 'false');
  await group.focus(); await page.keyboard.press('Enter');
  await expect(page.getByRole('table', { name: 'Schau Linux 2 (4)' }).locator('tbody tr')).toHaveCount(4);
  await page.getByRole('button', { name: 'Schau Linux 1 (4)' }).click();
  await expect(page.locator('.group tbody tr')).toHaveCount(8);
  await top(page);
  await checkA11y(page, 'servers in groups');
  // the order counts in every group, the focus stays, choosing works across groups
  await page.getByRole('table', { name: 'Schau Linux 2 (4)' }).getByRole('button', { name: 'Name', exact: true }).click();
  await expect(page.getByRole('table', { name: 'Schau Linux 2 (4)' }).locator('tbody th').first()).toHaveText('schau10');
  await expect(page.locator('.group tbody tr')).toHaveCount(8);
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await expect(page.getByText('8 Server ausgewählt')).toBeVisible();
  await page.getByRole('button', { name: 'Schlagworte ändern' }).click();
  await dialog(page).getByLabel('Hinzufügen').fill('schaustück');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/group=os/); // still grouped, and the groups are open again
  await expect(page.locator('.group tbody tr')).toHaveCount(8);

  // chart: the numbers are the table, each leads to exactly these
  await page.getByLabel('Ansicht').selectOption('chart');
  await page.getByLabel('Aufteilen nach').selectOption('tag');
  await expect(page.getByRole('row', { name: /schaustück 8 67\s%/ })).toBeVisible();
  await expect(page.getByText('Ohne Angabe zu „Schlagwort“ oder ohne Leserecht dafür: 4.')).toBeVisible();
  await top(page);
  await checkA11y(page, 'servers as a chart');
  await page.reload();
  await page.getByRole('link', { name: 'schaustück' }).click();
  await count(page, '8 Server');
  await expect(page.getByRole('combobox', { name: 'Schlagwort' })).toHaveValue('schaustück');

  // the other lists have the same; columns are chosen for each
  await page.goto('/#/sites?q=schau');
  await count(page, 'Webseiten: 12');
  await page.getByText('Darstellung und Spalten').click();
  await page.getByRole('group', { name: 'Spalten' }).getByLabel('Aussteller').check();
  await expect(page.getByRole('columnheader', { name: 'Aussteller' })).toBeVisible();
  await page.getByLabel('Ansicht').selectOption('cards');
  await expect(page.locator('main .cards > li')).toHaveCount(12);
  await top(page);
  await checkA11y(page, 'websites as cards');
  await page.getByLabel('Ansicht').selectOption('table');
  expect((await csv(page, 'serverinventar-webseiten.csv')).length).toBe(13);
  await page.getByLabel('Gruppieren nach').selectOption('kind');
  await expect(page.getByRole('button', { name: 'WordPress (6)' })).toBeVisible();

  // somebody responsible for several at once
  await page.getByRole('button', { name: 'WordPress (6)' }).click();
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText('Wähle eine Person oder Stelle.');
  await checkA11y(page, 'responsible for several');
  await dialog(page).getByLabel(/Person oder Stelle/).selectOption({ label: 'Vera Schau (vera@example.com)' });
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Zuständig' }).selectOption({ label: 'Vera Schau' });
  await count(page, 'Webseiten: 6');
  for (const [kind, by, row] of [['apps', 'support', /Support beendet 4/], ['containers', 'state', null], ['warnings', 'rule', null]]) {
    await page.goto(`/#/${kind}?view=chart&group=${by}${kind === 'apps' ? '&q=schau' : ''}`);
    await expect(page.locator('main > .count')).not.toBeEmpty();
    if (row) await expect(page.getByRole('row', { name: row })).toBeVisible();
    await checkA11y(page, `${kind} as a chart`);
    await csv(page, { apps: 'serverinventar-anwendungen.csv', containers: 'serverinventar-container.csv', warnings: 'serverinventar-warnungen.csv' }[kind]);
  }

  // duties of applications and containers use the same dialog
  for (const kind of ['apps', 'containers']) {
    await page.goto(`/#/${kind}?q=schau1.`);
    await expect(page.locator('main > .count')).toHaveText(/: 1$/);
    await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
    await page.getByRole('button', { name: 'Zuständige ändern' }).click();
    await dialog(page).getByLabel(/Person oder Stelle/).selectOption({ label: 'Vera Schau (vera@example.com)' });
    await dialog(page).getByRole('button', { name: 'Speichern' }).click();
    await expect(dialog(page)).toHaveCount(0);
  }

  // on paper: the table with its headings, without the controls
  await page.goto('/#/hosts?q=schau');
  await count(page, '12 Server');
  await page.emulateMedia({ media: 'print' });
  await expect(page.getByText(/^Stand: .* Suche: schau$/)).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'Betriebssystem' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Betriebssystem' })).toBeVisible();
  await expect(page.locator('.look')).toBeHidden();
  await page.emulateMedia({ media: 'screen' });
});

test('updates, changes, calendar, history and search', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Fehlende Updates');
  await h1(page, 'Fehlende Updates');
  await page.getByLabel('Suche', { exact: true }).fill('schaupaket');
  await count(page, 'Pakete: 2');
  await expect(page.locator('tbody th')).toHaveText(['schaupaket1', 'schaupaket2']); // missing on 8 and on 4
  await expect(page.getByRole('columnheader', { name: 'Fehlt auf' })).toHaveAttribute('aria-sort', 'descending');
  await page.getByRole('button', { name: 'Fehlt auf' }).click();
  await expect(page.locator('tbody th')).toHaveText(['schaupaket2', 'schaupaket1']);
  expect((await csv(page, 'serverinventar-updates.csv')).length).toBe(3);
  await top(page);
  await checkA11y(page, 'updates');
  await page.getByRole('link', { name: 'schaupaket2' }).click();
  await count(page, '4 Server');
  await expect(page.getByText('Nur Server, denen ein Update für schaupaket2 fehlt.')).toBeVisible();
  await page.getByRole('button', { name: 'Alle zeigen' }).click();
  await expect(page.getByText('Nur Server, denen')).toBeHidden();

  // changes: on and on, without a total
  await menu(page, 'Änderungen');
  await h1(page, 'Änderungen');
  await page.getByLabel('Suche', { exact: true }).fill('schau');
  await expect(page).toHaveURL(/q=schau/);
  await count(page, 'Gezeigte Änderungen: 50');
  await page.getByRole('button', { name: 'Ältere Änderungen zeigen' }).click();
  await count(page, 'Gezeigte Änderungen: 60');
  await expect(page.locator('tbody tr').nth(50)).toBeFocused();
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau (198.18.0.0/24)' });
  await page.getByRole('combobox', { name: 'Bereich' }).selectOption('system');
  await page.getByRole('combobox', { name: 'Angabe' }).selectOption('kernel');
  await expect(page.getByRole('row', { name: /schau12 .*6\.1\.5 6\.1\.6/ })).toBeVisible();
  await csv(page, 'serverinventar-aenderungen.csv');
  await page.getByLabel('Bis', { exact: true }).fill('2020-01-01');
  await expect(page.getByText('Dazu gibt es keine Änderungen.')).toBeVisible();
  await top(page);
  await checkA11y(page, 'changes');

  // what ends when: every entry leads to exactly these
  await menu(page, 'Ablaufkalender');
  await h1(page, 'Ablaufkalender');
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau (198.18.0.0/24)' });
  await expect(page.getByRole('heading', { name: 'Schon abgelaufen' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Support von Schau Linux 1 (Server: 4)' })).toBeVisible();
  await checkA11y(page, 'expiry calendar');
  await page.getByRole('link', { name: 'Support von Schau-DB 2 (Anwendungen: 4)' }).click();
  await count(page, 'Anwendungen: 4');
  await page.goBack();
  await page.getByLabel('Ansicht').selectOption('month');
  await expect(page.getByRole('table')).toBeVisible();
  const month = await page.locator('main h2').textContent();
  await page.getByRole('button', { name: 'Nächster Monat' }).click();
  await expect(page.locator('main h2')).not.toHaveText(month);
  await expect(page.locator('main h2')).toBeFocused();
  await checkA11y(page, 'expiry calendar, one month');

  // history: by keyboard to the day on which four were critical
  await menu(page, 'Verlauf der Stufen');
  await h1(page, 'Verlauf der Stufen');
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau (198.18.0.0/24)' });
  const slider = page.getByRole('slider', { name: 'Tag wählen' });
  await slider.focus(); await page.keyboard.press('Home');
  await expect(slider).toHaveAttribute('aria-valuetext', /: Critical 4, Hard 0, Soft 0, Unbekannt 0, In Ordnung 8$/);
  await expect(page.locator('.history .row').first()).toContainText('Critical 4');
  await expect(page.getByRole('table', { name: 'Alle Tage als Tabelle' }).locator('tbody tr')).toHaveCount(21);
  await checkA11y(page, 'history');

  // one field for everything, from the start page and from the top of every page
  await page.goto('/#/');
  await page.getByLabel('Alles durchsuchen').fill('s');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('search').getByRole('alert')).toHaveText('Gib mindestens zwei Zeichen ein.');
  await page.getByLabel('Alles durchsuchen').fill('schau');
  await page.keyboard.press('Enter');
  await h1(page, 'Suche');
  for (const name of ['Server (12)', 'Webseiten (12)', 'Anwendungen (12)', 'Fehlende Updates (2)', 'Netze (1)', 'Zuständige (1)']) await expect(page.getByRole('heading', { name })).toBeVisible();
  await checkA11y(page, 'search');
  await page.getByRole('link', { name: 'Alle in „Server“ zeigen' }).click();
  await count(page, '12 Server');
  await page.getByRole('link', { name: 'Suche', exact: true }).click();
  await expect(page.getByLabel('Alles durchsuchen')).toBeFocused();
  await page.getByLabel('Alles durchsuchen').fill('<b>gibtesnicht');
  await page.getByRole('button', { name: 'Suchen' }).click();
  await expect(page.getByText('Zu „<b>gibtesnicht“ gibt es nichts.')).toBeVisible();
});

test('all of it on a small screen, dark, in English', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 320, height: 640 }, colorScheme: 'dark', permissions: ['notifications'] });
  const page = await context.newPage();
  await page.addInitScript(() => localStorage.setItem('si-hosts-view', 'cards'));
  await loginByCommand(page, 'admin@example.com');
  for (const at of ['', 'search?q=schau', 'hosts?q=schau&group=updates', 'hosts?q=schau&view=chart&group=level', 'sites?q=schau&view=chart&group=certificate', 'updates', 'changes?q=schau', 'calendar', 'calendar?view=month', 'history', 'warnings']) {
    await page.goto(`/#/${at}`);
    await expect(page.locator('h1')).toBeVisible();
    await page.waitForLoadState('networkidle');
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${at} is wider than the screen`).toBeLessThanOrEqual(0);
    await checkA11y(page, `${at || 'start'} on a small screen, dark`);
  }
  await context.close();
});
