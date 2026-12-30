// What puts the inventory together: groups, charts, updates, changes, expiry calendar, history, search.
import { readFileSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { checkA11y, loginByCommand, mailLink, menu, sql, track, writeRequests } from './helpers.js';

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
    // and what is a test system is said there, too
    for (const [is, n] of [['yes', 1], ['inherit', 0]]) {
      await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
      await page.getByRole('button', { name: 'Testmarkierung ändern' }).click();
      await dialog(page).getByLabel('Einstufung').selectOption(is);
      await confirm(page);
      await expect(page.locator('main tbody').getByText('□ Test')).toHaveCount(n);
    }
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
  const slider = page.getByRole('slider', { name: 'Tag wählen' });
  await slider.evaluate(x => { x.dataset.old = ''; });
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau (198.18.0.0/24)' });
  await expect(slider).not.toHaveAttribute('data-old', ''); // drawn again for this network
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

const confirm = async (page, name = 'Speichern') => { await dialog(page).getByRole('button', { name, exact: true }).click(); await expect(dialog(page)).toHaveCount(0); };
const tile = (page, name) => page.locator('.board > .card').filter({ has: page.getByRole('heading', { name, exact: true }) });

test('saved views, own tiles, menu and first page', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  // the overview the app brings along: levels, what to do, new warnings, distribution, what ends, changes
  await expect(tile(page, 'Zustand der Server')).toContainText('Critical');
  await expect(tile(page, 'Zu tun').getByRole('link', { name: 'Server', exact: true })).toHaveAttribute('href', '#/hosts');
  await expect(tile(page, 'Alle Server nach: Betriebssystem').getByRole('table')).toBeVisible();
  await expect(tile(page, 'Ablauf in den nächsten 90 Tagen')).toContainText('Zertifikat von www.schau1.example.com');
  await expect(tile(page, 'Letzte Änderungen').getByRole('listitem')).toHaveCount(5);
  await page.waitForLoadState('networkidle');
  await checkA11y(page, 'overview with tiles');

  // a list with filter, columns and look gets a name
  await page.goto('/#/hosts?q=schau&support=ended');
  await count(page, '4 Server');
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Ansicht', { exact: true }).selectOption('cards');
  await page.getByRole('button', { name: 'Ansicht speichern' }).click();
  await expect(dialog(page).getByLabel(/^Name/)).toBeFocused();
  await checkA11y(page, 'dialog to save a view');
  await dialog(page).getByLabel(/^Name/).fill('Schau ohne Support');
  await dialog(page).getByLabel('Mit Link teilen').check();
  await page.keyboard.press('Enter');
  await h1(page, 'Schau ohne Support');
  await count(page, '4 Server');
  await expect(page.locator('.cards > li')).toHaveCount(4);
  await expect(page.getByRole('button', { name: 'Änderungen speichern' })).toBeHidden();
  await page.evaluate(() => localStorage.removeItem('si-hosts-view')); // the view knows by itself how it looks

  // changing it is said, and saved only when asked for
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Sortieren nach').selectOption('-name');
  await expect(page.locator('main')).toContainText('geändert, noch nicht gespeichert');
  await page.getByRole('button', { name: 'Änderungen speichern' }).click();
  await expect(page.locator('main')).not.toContainText('geändert, noch nicht gespeichert');
  await checkA11y(page, 'saved view');
  await page.goto('/#/profile');
  await menu(page, 'Schau ohne Support');
  await h1(page, 'Schau ohne Support');
  await expect(page.locator('.cards > li').first()).toContainText('schau12');
  await page.getByRole('button', { name: 'Menü', exact: true }).click();
  await expect(page.locator('#nav [aria-current=page]')).toHaveText('Schau ohne Support');
  await page.keyboard.press('Escape');

  // one for everyone, from another list
  await page.goto('/#/sites?q=schau&kind=wordpress');
  await page.getByRole('button', { name: 'Ansicht speichern' }).click();
  await dialog(page).getByLabel(/^Name/).fill('Schau mit WordPress');
  await dialog(page).getByLabel('Für alle in das Menü').check();
  await confirm(page);
  await h1(page, 'Schau mit WordPress');
  await menu(page, 'Alle Ansichten und Seiten');
  await h1(page, 'Ansichten');
  await expect(page.getByRole('table', { name: 'Eigene Ansichten' }).getByRole('row', { name: /Schau ohne Support/ })).toContainText('Alle mit dem Link');
  await checkA11y(page, 'views');
  await page.getByRole('button', { name: 'Bearbeiten Schau mit WordPress' }).click();
  await expect(dialog(page).getByLabel('Für alle in das Menü')).toBeDisabled();
  await dialog(page).getByLabel(/^Name/).fill('Schau: WordPress');
  await confirm(page);
  await expect(page.getByRole('link', { name: 'Schau: WordPress' })).toBeVisible();

  // the own overview: tiles added, moved and removed by keyboard; first page and menu
  await menu(page, 'Startseite und Menü einrichten');
  await page.getByLabel('Kacheln der Übersicht: selbst festlegen').check();
  const rows = page.locator('.tile-rows > li');
  await expect(rows).toHaveCount(6);
  for (const name of ['Neue Warnungen', 'Ablauf in den nächsten 90 Tagen', 'Letzte Änderungen', 'Zu tun']) await page.getByRole('button', { name: `Entfernen ${name}` }).click();
  await page.getByRole('button', { name: 'Kachel hinzufügen' }).click();
  await dialog(page).getByLabel('Art der Kachel').selectOption('share');
  await dialog(page).getByLabel('Ansicht', { exact: true }).selectOption({ label: 'Schau: WordPress' });
  await dialog(page).getByLabel('Verteilt nach').selectOption({ label: 'Zertifikat' });
  await checkA11y(page, 'tile dialog');
  await confirm(page, 'Übernehmen');
  await page.getByRole('button', { name: 'Kachel hinzufügen' }).click();
  await dialog(page).getByLabel('Art der Kachel').selectOption('number');
  await expect(dialog(page).getByLabel('Einträge')).toBeHidden();
  await dialog(page).getByLabel('Ansicht', { exact: true }).selectOption({ label: 'Schau ohne Support' });
  await dialog(page).getByLabel('Eigener Titel').fill('Bitte erneuern');
  await confirm(page, 'Übernehmen');
  await expect(rows.last()).toContainText('Bitte erneuern');
  const up = page.getByRole('button', { name: 'Nach oben Bitte erneuern' });
  await up.focus();
  for (let i = 0; i < 3; i++) await page.keyboard.press('Enter');
  await expect(rows.first()).toContainText('Bitte erneuern');
  await expect(up).toBeFocused();
  await expect(page.locator('#live')).toHaveText('Jetzt an Stelle 1');
  // by mouse as well
  await rows.nth(1).locator('.grip').scrollIntoViewIfNeeded();
  await rows.nth(1).locator('.grip').dragTo(rows.nth(3), { targetPosition: { x: 60, y: 110 } });
  await expect(rows.nth(3)).toContainText('Zustand der Server');
  await page.getByLabel('Startansicht: selbst festlegen').check();
  await page.getByLabel('Zuerst öffnen').selectOption({ label: 'Schau ohne Support' });
  await page.getByLabel('Seiten im Menü: selbst festlegen').check();
  await page.getByRole('checkbox', { name: 'Ablaufkalender' }).uncheck();
  await top(page);
  await checkA11y(page, 'arranging the start page');

  // leaving without saving asks first
  await page.getByRole('link', { name: 'Suche', exact: true }).click();
  await expect(dialog(page)).toBeVisible();
  await dialog(page).getByRole('button', { name: 'Speichern', exact: true }).click();
  await h1(page, 'Suche');
  await page.locator('a.brand').click();
  await h1(page, 'Schau ohne Support');
  await menu(page, 'Übersicht');
  await h1(page, 'Übersicht');
  await expect(page.locator('.board h2')).toHaveText(['Bitte erneuern', 'Alle Server nach: Betriebssystem', 'Schau: WordPress nach: Zertifikat', 'Zustand der Server']);
  await expect(tile(page, 'Bitte erneuern').locator('.figure')).toHaveText('4');
  await tile(page, 'Schau: WordPress nach: Zertifikat').getByRole('link', { name: 'läuft in 30 Tagen ab' }).click();
  await count(page, 'Webseiten: 6');
  await page.getByRole('button', { name: 'Menü', exact: true }).click();
  await expect(page.locator('#nav').getByRole('link', { name: 'Server', exact: true })).toBeVisible();
  await expect(page.locator('#nav').getByRole('link', { name: 'Ablaufkalender' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await page.goto('/#/views');
  await expect(page.locator('main').getByRole('link', { name: 'Ablaufkalender' })).toBeVisible(); // left out of the menu, not out of reach

  // a deleted view: the tile says so, the first page is the overview again
  await page.getByRole('button', { name: 'Löschen Schau ohne Support' }).click();
  await expect(dialog(page)).toContainText('Kacheln und Berichte damit bleiben stehen');
  await confirm(page, 'Löschen');
  await page.goto('/#/');
  await h1(page, 'Übersicht');
  await expect(tile(page, 'Bitte erneuern')).toContainText('Die Ansicht dieser Kachel gibt es nicht mehr.');
  await page.getByRole('link', { name: 'Startseite und Menü einrichten' }).click();
  await page.getByRole('button', { name: 'Alles auf Vorgabe zurücksetzen' }).click();
  await confirm(page, 'Alles auf Vorgabe zurücksetzen');
  await expect(page.getByLabel('Kacheln der Übersicht: selbst festlegen')).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Alles auf Vorgabe zurücksetzen' })).toHaveCount(0);
});

test('reports by mail', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Berichte per Mail');
  await page.getByRole('button', { name: 'Neuer Bericht' }).click();
  await dialog(page).getByLabel('Ansicht', { exact: true }).selectOption({ label: 'Schau: WordPress' });
  await dialog(page).getByLabel('Tag').selectOption({ label: 'Montag' });
  await dialog(page).getByLabel('Uhrzeit').selectOption({ label: '06:00' });
  await checkA11y(page, 'report dialog');
  await confirm(page);
  const row = page.getByRole('row', { name: /Schau: WordPress/ });
  await expect(row).toContainText('Jeden Montag um 06:00');
  await expect(row).toContainText('Noch nie');
  const t0 = Date.now();
  await page.getByRole('button', { name: 'Jetzt senden Schau: WordPress' }).click();
  await expect(row).toContainText('Einträge: 6');
  expect(await mailLink('admin@example.com', t0, /(www\.schau12\.example\.com)/)).toBe('www.schau12.example.com');
  await checkA11y(page, 'reports');
  await page.getByRole('button', { name: 'Bearbeiten Schau: WordPress' }).click();
  await dialog(page).getByLabel('Wann').selectOption('daily');
  await expect(dialog(page).getByLabel('Tag')).toBeHidden();
  await dialog(page).getByLabel('Pausieren').check();
  await confirm(page);
  await expect(row).toContainText('Täglich um 06:00');
  await expect(row).toContainText('Pausiert');
  await page.getByRole('button', { name: 'Löschen Schau: WordPress' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Du hast noch keinen Bericht.')).toBeVisible();
});

test('presets for a role and a person, and what that person sees', async ({ page, browser }) => {
  // Lea may only see the inventory, not the warnings
  sql(`DELETE FROM presets; DELETE FROM users WHERE email='lea@example.com'; DELETE FROM roles WHERE name='Lesen';
    INSERT INTO users (email, name) VALUES ('lea@example.com', 'Lea Leser'); INSERT INTO roles (name, perms) VALUES ('Lesen', '{inventory.view}');
    INSERT INTO role_members (role_id, user_id) SELECT r.id, u.id FROM roles r, users u WHERE r.name='Lesen' AND u.email='lea@example.com';`);
  const shared = sql("INSERT INTO views (owner_id, name, kind, query, shared) SELECT id, 'Schau geteilt', 'hosts', 'q=schau', true FROM users WHERE email='admin@example.com' RETURNING id");
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Vorgaben für Menü und Startseite');
  await page.getByRole('link', { name: 'Neue Vorgabe' }).click();
  await page.getByLabel('Gilt für').selectOption('role');
  await page.getByLabel(/^Welche/).selectOption({ label: 'Lesen' });
  await page.getByLabel(/^Fest:/).check();
  await page.getByLabel('Seiten im Menü: hier vorgeben').check();
  const pages = page.getByRole('group', { name: 'Im Menü zeigen' }).first();
  for (const box of await pages.getByRole('checkbox').all()) await box.uncheck();
  for (const name of ['Server', 'Webseiten', 'Warnungen']) await pages.getByRole('checkbox', { name, exact: true }).check();
  await page.locator('summary', { hasText: 'Webseiten' }).click();
  const look = page.getByRole('group', { name: 'Webseiten' });
  await look.getByLabel('Ansicht', { exact: true }).selectOption('cards');
  await look.getByLabel('Spalten vorgeben').check();
  for (const box of await look.getByRole('group', { name: 'Spalten' }).getByRole('checkbox').all()) await box.uncheck();
  await look.getByRole('checkbox', { name: 'Server', exact: true }).check();
  await top(page);
  await checkA11y(page, 'preset');
  await page.getByRole('button', { name: 'Speichern', exact: true }).click();
  await expect(page.getByRole('row', { name: /Rolle Lesen/ })).toContainText('Seiten im Menü, Darstellung der Listen');
  await expect(page.getByRole('row', { name: /Rolle Lesen/ })).toContainText('Fest');

  // the person comes before the role, here only for the first page
  await page.getByRole('link', { name: 'Neue Vorgabe' }).click();
  await page.getByLabel('Gilt für').selectOption('user');
  await page.getByLabel(/^Welche/).selectOption({ label: 'Lea Leser (lea@example.com)' });
  await page.getByLabel('Startansicht: hier vorgeben').check();
  await page.getByLabel('Zuerst öffnen').selectOption({ label: 'Schau: WordPress' });
  await page.getByRole('button', { name: 'Speichern', exact: true }).click();
  await expect(page.getByRole('row', { name: /Person Lea Leser/ })).toContainText('Änderbar');
  await checkA11y(page, 'presets');

  // the preview: menu and tiles with her rights
  await page.getByLabel('Person', { exact: true }).selectOption({ label: 'Lea Leser (lea@example.com)' });
  await page.getByRole('button', { name: 'Vorschau zeigen' }).click();
  await h1(page, 'Vorschau: Lea Leser');
  const menuCard = page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Seiten im Menü' }) });
  await expect(menuCard.locator('li')).toHaveText(['Server', 'Webseiten', 'Schau: WordPress']); // no warnings: the preset gives no right
  await expect(page.getByText('Nicht gezeigte Kacheln, weil dieser Person das Recht fehlt: 2')).toBeVisible();
  await expect(tile(page, 'Zu tun')).toBeVisible();
  await expect(tile(page, 'Zustand der Server')).toHaveCount(0);
  await page.waitForLoadState('networkidle');
  await checkA11y(page, 'preview');

  // and the same as she finds it
  const context = await browser.newContext({ locale: 'de-AT' });
  track(context);
  const lea = await context.newPage();
  await loginByCommand(lea, 'lea@example.com').catch(() => {}); // her first page is not the overview
  await lea.goto('/#/');
  await h1(lea, 'Schau: WordPress');
  await lea.getByRole('button', { name: 'Menü', exact: true }).click();
  await expect(lea.locator('#nav > ul > li > a')).toHaveText(['Start', 'Übersicht', 'Server', 'Webseiten', 'Profil', 'Anleitung', 'Über']);
  await lea.locator('#nav').getByRole('link', { name: 'Webseiten' }).click();
  await expect(lea.locator('.cards > li').first()).toBeVisible();
  await lea.getByText('Darstellung und Spalten').click();
  await expect(lea.getByText('Einen Teil der Darstellung hat die Verwaltung festgelegt.')).toBeVisible();
  await expect(lea.getByRole('group', { name: 'Spalten' })).toBeHidden();
  // the view of somebody else: only with the link, and without changing it
  await lea.goto(`/#/view/${shared}`);
  await h1(lea, 'Schau geteilt');
  await count(lea, '12 Server');
  await lea.getByLabel('Suche', { exact: true }).last().fill('schau1');
  await count(lea, '4 Server');
  await expect(lea.getByRole('button', { name: 'Als neue Ansicht speichern' })).toBeVisible();
  await expect(lea.getByRole('button', { name: 'Änderungen speichern' })).toBeHidden();
  await lea.goto('/#/view/999999');
  await h1(lea, 'Ansicht nicht gefunden');
  await lea.goto('/#/setup');
  await expect(lea.getByText('Das hat die Verwaltung festgelegt.')).toHaveCount(1);
  await expect(lea.getByLabel('Startansicht: selbst festlegen')).toBeEnabled();
  await checkA11y(lea, 'arranging with a fixed preset');
  await context.close();

  // changing and deleting
  await page.getByRole('link', { name: 'Zurück zu den Vorgaben' }).click();
  await page.getByRole('link', { name: 'Bearbeiten Rolle Lesen' }).click();
  await h1(page, 'Vorgabe ändern: Rolle Lesen');
  await expect(page.getByLabel('Seiten im Menü: hier vorgeben')).toBeChecked();
  await page.getByLabel('Rang').fill('5');
  await page.getByRole('button', { name: 'Speichern', exact: true }).click();
  await expect(page.getByRole('row', { name: /Rolle Lesen/ })).toContainText('5');
  for (const name of ['Rolle Lesen', 'Person Lea Leser (lea@example.com)']) { await page.getByRole('button', { name: `Löschen ${name}` }).click(); await confirm(page, 'Löschen'); }
  await expect(page.getByText('Es gibt noch keine Vorgabe.')).toBeVisible();
  await page.goto('/#/views');
  await page.getByRole('button', { name: 'Löschen Schau: WordPress' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Es gibt noch keine Ansicht für alle.')).toBeVisible();
});

/** Does something with the app in English: the language belongs to the account. */
async function inEnglish(page, work) {
  sql("UPDATE users SET lang='en' WHERE email='admin@example.com'");
  try {
    await page.reload();
    await expect(page.getByRole('button', { name: 'Menu', exact: true })).toBeVisible();
    await work();
  } finally { sql("UPDATE users SET lang='de' WHERE email='admin@example.com'"); }
}

test('all of it on a small screen, dark, in English', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 320, height: 640 }, colorScheme: 'dark', permissions: ['notifications'] });
  const page = await context.newPage();
  await page.addInitScript(() => localStorage.setItem('si-hosts-view', 'cards'));
  await loginByCommand(page, 'admin@example.com');
  await inEnglish(page, async () => {
    for (const at of ['', 'search?q=schau', 'hosts?q=schau&group=updates', 'hosts?q=schau&view=chart&group=level', 'sites?q=schau&view=chart&group=certificate', 'updates', 'changes?q=schau', 'calendar', 'calendar?view=month', 'history', 'warnings', 'view/critical', 'views', 'suggestions', 'sources', 'setup', 'reports', 'admin/presets', 'admin/presets/new']) {
      await page.goto(`/#/${at}`);
      await expect(page.locator('h1')).toBeVisible();
      await page.waitForLoadState('networkidle');
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${at} is wider than the screen`).toBeLessThanOrEqual(0);
      await checkA11y(page, `${at || 'start'} on a small screen, dark`);
    }
  });
  await context.close();
});

test('data protection: enter, what applies, what is missing, and the role for it', async ({ page, browser }) => {
  sql(`DELETE FROM privacy; UPDATE sites SET test=NULL; UPDATE hosts SET test=false; DELETE FROM users WHERE email='dora@example.com'; DELETE FROM roles WHERE name='Datenschutz'; INSERT INTO users (email, name) VALUES ('dora@example.com', 'Dora Schutz');
    INSERT INTO duties (contact_id, duty, host_id) SELECT c.id, 'technical', h.id FROM contacts c, hosts h WHERE c.name='Vera Schau' AND h.name='schau1' ON CONFLICT DO NOTHING;`);
  await loginByCommand(page, 'admin@example.com');

  // the role for it, suggested and given to somebody who sees nothing else
  await page.goto('/#/admin/roles');
  await page.getByRole('button', { name: 'Rolle für Datenschutz anlegen' }).click();
  await expect(dialog(page).getByRole('checkbox', { checked: true })).toHaveCount(3);
  await confirm(page);
  await expect(page.getByRole('rowheader', { name: 'Datenschutz' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Rolle für Datenschutz anlegen' })).toHaveCount(0);
  sql("INSERT INTO role_members (role_id, user_id) SELECT r.id, u.id FROM roles r, users u WHERE r.name='Datenschutz' AND u.email='dora@example.com'");

  // for the whole network: who processes the data
  await page.goto('/#/networks');
  await page.getByRole('link', { name: 'Schau', exact: true }).click();
  await h1(page, 'Schau');
  await expect(page.getByText('Hier ist nichts eingetragen.')).toBeVisible();
  await page.getByRole('link', { name: 'Angaben ansehen' }).click();
  await h1(page, 'Datenschutz: Schau');
  await page.getByRole('button', { name: 'Angaben eintragen' }).click();
  await expect(dialog(page).getByLabel('Name der Stelle')).toBeHidden();
  await dialog(page).getByLabel('Auftragsverarbeiter', { exact: true }).selectOption('some');
  await dialog(page).getByRole('button', { name: 'Auftragsverarbeiter hinzufügen' }).click();
  await dialog(page).getByLabel('Name der Stelle').fill('Hoster Beispiel');
  await dialog(page).getByLabel('Leistung').fill('Betrieb');
  await checkA11y(page, 'dialog for data protection');
  await confirm(page);
  await expect(page.getByText('Hoster Beispiel')).toBeVisible();
  await expect(page.getByText('Vertrag nicht bekannt')).toBeVisible();
  await checkA11y(page, 'data protection of a network');

  // the person for data protection: only this in the menu, the names of those responsible, nothing technical
  const context = await browser.newContext({ locale: 'de-AT' });
  track(context);
  const dora = await context.newPage();
  await loginByCommand(dora, 'dora@example.com');
  await dora.getByRole('button', { name: 'Menü', exact: true }).click();
  await expect(dora.locator('#nav > ul > li > a')).toHaveText(['Übersicht', 'Datenschutz', 'Zuständige', 'Profil', 'Anleitung', 'Über']);
  await dora.locator('#nav').getByRole('link', { name: 'Datenschutz' }).click();
  await h1(dora, 'Datenschutz');
  await dora.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Schau' });
  await count(dora, /^12 Einträge/);
  await dora.getByRole('combobox', { name: 'Fehlende Angaben' }).selectOption('responsible');
  await count(dora, '5 Einträge'); // schau1 has somebody, the six with WordPress too
  await expect(dora.getByRole('link', { name: 'www.schau1.example.com', exact: true })).toHaveCount(0);
  const lines = await csv(dora, 'serverinventar-datenschutz.csv');
  expect(lines).toHaveLength(6);
  await dora.getByRole('combobox', { name: 'Fehlende Angaben' }).selectOption('');
  await top(dora);
  await checkA11y(dora, 'data protection overview');

  // several at once, then one of them in detail
  await dora.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await dora.getByRole('button', { name: 'Angabe eintragen' }).click();
  await dialog(dora).getByLabel(/^Personenbezogene Daten/).selectOption('yes');
  await checkA11y(dora, 'dialog for several');
  await confirm(dora);
  await dora.getByRole('combobox', { name: 'Personenbezogene Daten' }).selectOption('yes');
  await count(dora, /^12 Einträge/);
  await dora.getByRole('link', { name: 'www.schau1.example.com', exact: true }).click();
  await h1(dora, 'Datenschutz: www.schau1.example.com');
  await expect(dora.getByRole('link', { name: 'Technische Angaben' })).toHaveCount(0);
  await expect(dora.getByText('Vera Schau')).toBeVisible();
  await expect(dora.getByRole('listitem').filter({ hasText: 'Vertrag mit Auftragsverarbeiter fehlt' })).toBeVisible();
  await dora.getByRole('button', { name: 'Angaben eintragen' }).click();
  await dialog(dora).getByRole('checkbox', { name: 'Kontaktdaten' }).check();
  await dialog(dora).getByRole('checkbox', { name: 'Gesundheit' }).check();
  await dialog(dora).getByLabel('Zweck').fill('Kurse');
  await dialog(dora).getByRole('checkbox', { name: 'Vertrag (lit. b)' }).check();
  await dialog(dora).getByLabel('Löschfrist').fill('6 Monate');
  await dialog(dora).getByLabel('Auftragsverarbeiter', { exact: true }).selectOption('none');
  await confirm(dora);
  await expect(dora.getByText('✓ Vollständig')).toBeVisible();
  await expect(dora.getByText('Gesundheit (besonders geschützt)')).toBeVisible();
  await dora.getByRole('button', { name: 'Als geprüft vermerken' }).click();
  await expect(dora.getByText(/^Zuletzt geprüft am .* von Dora Schutz$/)).toBeVisible();
  await checkA11y(dora, 'data protection of a website');
  await dora.goto('/#/privacy?data=special');
  await count(dora, /^1 Eintr/);

  // test systems are left out: one website on its page, then a whole server with all on it
  await page.goto(`/#/sites/${sql("SELECT id FROM sites WHERE name='www.schau1.example.com'")}`);
  await h1(page, 'www.schau1.example.com');
  await page.getByRole('button', { name: 'Testmarkierung ändern' }).click();
  await expect(dialog(page).getByLabel('Einstufung')).toHaveValue('inherit');
  await dialog(page).getByLabel('Einstufung').selectOption('yes');
  await checkA11y(page, 'dialog for a test system');
  await confirm(page);
  await expect(page.getByText(/^Als Testsystem markiert/)).toBeVisible();
  await expect(page.getByText(/Hier sind personenbezogene Daten eingetragen/)).toBeVisible(); // it was said above
  await top(page);
  await checkA11y(page, 'a website that is a test system');
  await page.goto('/#/hosts?q=schau2');
  await count(page, '1 Server');
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'Testmarkierung ändern' }).click();
  await expect(dialog(page).getByLabel('Einstufung').locator('option')).toHaveCount(2);
  await dialog(page).getByLabel('Einstufung').selectOption('yes');
  await confirm(page);
  await expect(page.getByRole('row', { name: /schau2 Test/ })).toBeVisible();
  await page.getByRole('combobox', { name: 'Testsystem' }).selectOption('no');
  await count(page, '0 Server');
  await dora.goto('/#/privacy?kind=sites&q=schau');
  await count(dora, /^10 Einträge/);
  await expect(dora.getByText('Testsysteme, hier nicht enthalten: 2')).toBeVisible();
  await dora.getByRole('button', { name: 'Testsysteme ansehen' }).click();
  await count(dora, /^2 Einträge/);
  await expect(dora.getByRole('button', { name: 'Ohne Testsysteme' })).toBeFocused();
  await top(dora);
  await checkA11y(dora, 'the test systems in data protection');
  await dora.getByRole('button', { name: 'Ohne Testsysteme' }).click();
  await count(dora, /^10 Einträge/);
  for (const at of ['hosts', 'sites']) expect((await dora.request.get(`/api/v1/${at}`)).status()).toBe(403);
  await context.close();

  // on a small screen, dark, in English
  const small = await browser.newContext({ viewport: { width: 320, height: 640 }, colorScheme: 'dark' });
  const en = await small.newPage();
  await loginByCommand(en, 'admin@example.com');
  await inEnglish(en, async () => {
    const net = sql("SELECT id FROM networks WHERE name='Schau'"), site = sql("SELECT id FROM sites WHERE name='www.schau1.example.com'");
    for (const at of ['privacy', 'privacy?kind=hosts&view=cards', 'privacy?view=chart&group=missing', 'privacy?test=yes', `privacy/networks/${net}`, `privacy/sites/${site}`]) {
      await en.goto(`/#/${at}`);
      await expect(en.locator('h1')).toContainText('Data protection');
      await en.waitForLoadState('networkidle');
      expect(await en.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${at} is wider than the screen`).toBeLessThanOrEqual(0);
      await checkA11y(en, `${at} on a small screen, dark`);
    }
  });
  await small.close();
});

test('records of processing: switch on, enter, read, take along and switch off', async ({ page, browser }) => {
  sql(`DELETE FROM privacy; UPDATE sites SET test=NULL; UPDATE hosts SET test=name='schau2'; UPDATE settings SET register=false, register_controller='', register_joint='', register_representative='', register_officer=''`);
  const site = sql("SELECT id FROM sites WHERE name='www.schau1.example.com'"), nav = page.locator('#nav').getByRole('link', { name: 'Verarbeitungsverzeichnis' });
  await loginByCommand(page, 'admin@example.com');
  await expect(nav).toHaveCount(0);
  await page.goto('/#/register');
  await expect(page.getByRole('alert')).toContainText('ist ausgeschaltet');

  // switched on by an admin, with who answers for it
  await page.goto('/#/admin/privacy');
  await h1(page, 'Datenschutz');
  await page.getByLabel(/als Verarbeitungsverzeichnis verwenden/).check();
  await page.getByLabel('Verantwortlicher').fill('Verein Beispiel\nHauptstraße 1');
  await page.getByLabel('Datenschutzbeauftragte Person').fill('Dora Schutz, dora@example.com');
  await checkA11y(page, 'settings for data protection');
  await page.getByRole('button', { name: 'Speichern' }).click();
  await page.getByRole('link', { name: 'Verarbeitungsverzeichnis öffnen' }).click();
  await h1(page, 'Verarbeitungsverzeichnis');
  await expect(page.getByText('Verein Beispiel')).toBeVisible();
  await expect(page.getByText(/^Noch keine Verarbeitungstätigkeit/)).toBeVisible();
  await expect(page.locator('dd', { has: page.getByRole('link', { name: /^Webseiten: / }) })).toContainText('Server: ');

  // what Art. 30 asks for, at a website
  await page.goto(`/#/privacy/sites/${site}`);
  await h1(page, 'Datenschutz: www.schau1.example.com');
  await page.getByRole('button', { name: 'Angaben eintragen' }).click();
  const d = dialog(page);
  await d.getByLabel(/^Personenbezogene Daten/).selectOption('yes');
  await d.getByRole('checkbox', { name: 'Kunden' }).check();
  await d.getByLabel('Weitere Personengruppen').fill('Zusteller');
  await d.getByRole('checkbox', { name: 'Kontaktdaten' }).check();
  await d.getByLabel('Zweck').fill('Kurse');
  await d.getByRole('checkbox', { name: 'Vertrag (lit. b)' }).check();
  await d.getByLabel('Löschfrist').fill('6 Monate');
  await d.getByLabel('Auftragsverarbeiter', { exact: true }).selectOption('none');
  await d.getByLabel('Empfänger', { exact: true }).selectOption('some');
  await d.getByRole('button', { name: 'Empfänger hinzufügen' }).click();
  await d.getByRole('group', { name: 'Liste der Empfänger' }).getByLabel('Name oder Art des Empfängers').fill('Bank Beispiel');
  await d.getByLabel('Übermittlung in ein Drittland').selectOption('some');
  await d.getByRole('button', { name: 'Übermittlung hinzufügen' }).click();
  await d.getByLabel('Land oder Organisation').fill('USA');
  await d.getByRole('checkbox', { name: 'Regelmäßige Updates' }).check();
  await d.getByLabel('Weitere Maßnahmen').fill('Notfallplan');
  await checkA11y(page, 'dialog with everything of Art. 30');
  await confirm(page);
  await expect(page.getByRole('listitem').filter({ hasText: 'Garantie für Drittland fehlt' })).toBeVisible();
  for (const text of ['Zusteller', 'Bank Beispiel', 'USA', 'Garantie nicht bekannt', 'Notfallplan']) await expect(page.locator('main').getByText(text)).toBeVisible();
  await page.getByRole('button', { name: 'Angaben eintragen' }).click();
  await expect(d.getByLabel('Land oder Organisation')).toHaveValue('USA');
  await d.getByLabel('Garantie').selectOption('clauses');
  await confirm(page);
  await expect(page.getByText('USA · Standarddatenschutzklauseln (Art. 46)')).toBeVisible();

  // the records: one activity, and its number leads to the website
  await page.goto('/#/register');
  await h1(page, 'Verarbeitungsverzeichnis');
  const activity = page.locator('section', { has: page.getByRole('heading', { name: 'Kurse' }) });
  for (const text of ['Kunden', 'Zusteller', 'Bank Beispiel', '6 Monate', 'Regelmäßige Updates']) await expect(activity).toContainText(text);
  await checkA11y(page, 'records of processing');
  const lines = await csv(page, 'serverinventar-verzeichnis.csv');
  expect(lines.join('\n')).toContain('USA, Standarddatenschutzklauseln (Art. 46)');
  await page.emulateMedia({ media: 'print' });
  await expect(page.getByText(/^Stand: /)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Drucken' })).toBeHidden();
  await page.emulateMedia({ media: null });
  await expect(page.locator('main p').filter({ hasText: 'Als Testsystem markiert' })).toContainText('Server: 1');
  await activity.getByRole('link', { name: 'Webseiten: 1' }).first().click();
  await h1(page, 'Datenschutz');
  await count(page, /^1 Eintr/);
  await expect(page.getByText('Nur die Tätigkeit „Kurse“.')).toBeVisible();
  await expect(page.getByRole('link', { name: 'www.schau1.example.com', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Alle Tätigkeiten' }).click();
  await expect(page.getByText('Nur die Tätigkeit „Kurse“.')).toBeHidden();
  await page.getByRole('combobox', { name: 'Betroffene Personen' }).selectOption('customers');
  await page.getByRole('combobox', { name: 'Übermittlung in ein Drittland' }).selectOption('some');
  await count(page, /^1 Eintr/);

  // on a small screen, dark, in English
  const small = await browser.newContext({ viewport: { width: 320, height: 640 }, colorScheme: 'dark' });
  const en = await small.newPage();
  await loginByCommand(en, 'admin@example.com');
  await inEnglish(en, async () => {
    for (const [at, title] of [['register', 'Records of processing'], ['admin/privacy', 'Data protection'], ['privacy?view=chart&group=transfer', 'Data protection']]) {
      await en.goto(`/#/${at}`);
      await h1(en, title);
      await en.waitForLoadState('networkidle');
      expect(await en.evaluate(() => document.documentElement.scrollWidth - innerWidth), `${at} is wider than the screen`).toBeLessThanOrEqual(0);
      await checkA11y(en, `${at} on a small screen, dark`);
    }
  });
  await small.close();

  // off again: the page is gone, what was entered stays and no longer counts as missing
  await page.goto('/#/admin/privacy');
  await page.getByLabel(/als Verarbeitungsverzeichnis verwenden/).uncheck();
  await page.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByRole('link', { name: 'Verarbeitungsverzeichnis öffnen' })).toBeHidden();
  await expect(nav).toHaveCount(0);
  await page.goto(`/#/privacy/sites/${site}`);
  await h1(page, 'Datenschutz: www.schau1.example.com');
  await expect(page.getByText('Notfallplan')).toBeVisible();
  await expect(page.getByText('Schutzmaßnahmen fehlen')).toHaveCount(0);
});
