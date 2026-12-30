import { test, expect } from '@playwright/test';
import { loginByCommand, checkA11y, menu, track, newPage, saves, writeRequests } from './helpers.js';

test.describe.configure({ mode: 'serial' });
test.beforeEach(({ context }) => { track(context); });
test.afterAll(() => writeRequests());

const h1 = (page, name) => expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
const dialog = (page) => page.getByRole('dialog').filter({ visible: true });
/** Presses "Speichern" (or name) in the open dialog and waits until it is closed. */
async function confirm(page, name = 'Speichern') {
  const dlg = dialog(page);
  await dlg.getByRole('button', { name, exact: true }).click();
  await expect(dlg).toHaveCount(0);
}
const count = (page, text) => expect(page.locator('.count')).toHaveText(text);
const names = (page) => page.locator('table.hosts tbody th');

test('networks, lists, contacts and servers: add, find, change, trash', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await expect(page.getByText('Es gibt noch keine Server.')).toBeVisible();
  await checkA11y(page, 'overview without servers');

  // a network
  await menu(page, 'Netze');
  await h1(page, 'Netze');
  await expect(page.getByText('Es gibt noch keine Netze')).toBeVisible();
  await page.getByRole('button', { name: 'Netz anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Büro');
  await dialog(page).getByLabel('Adressbereich').fill('10.1.0.0');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('CIDR');
  await checkA11y(page, 'network dialog');
  await dialog(page).getByLabel('Adressbereich').fill('10.1.0.0/16');
  await confirm(page);
  await h1(page, 'Büro');
  await page.getByRole('link', { name: 'Zu allen Netzen' }).click();
  await page.getByRole('button', { name: 'Netz anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Datenbanken');
  await dialog(page).getByLabel('Adressbereich').fill('10.1.5.0/24');
  await confirm(page);
  await expect(page.getByRole('link', { name: 'Büro (10.1.0.0/16)' })).toBeVisible(); // it is inside the first
  await menu(page, 'Netze');
  await page.getByLabel('Netze filtern').fill('daten');
  await expect(page.getByRole('row', { name: /Büro 10.1.0.0/ })).toBeHidden();
  await checkA11y(page, 'networks');

  // a list
  await menu(page, 'Listen');
  await page.getByRole('button', { name: 'Liste anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Kunden');
  await confirm(page);
  await h1(page, 'Kunden');

  // people and units
  await menu(page, 'Zuständige');
  for (const [name, mail] of [['Anna Berger', 'anna@example.com'], ['IT-Betrieb', '']]) {
    await page.getByRole('button', { name: 'Person oder Stelle anlegen' }).click();
    await dialog(page).getByLabel('Art').selectOption(mail ? 'person' : 'unit');
    await dialog(page).getByLabel('Name').fill(name);
    await dialog(page).getByLabel('E-Mail-Adresse').fill(mail);
    await dialog(page).getByLabel('Telefon').fill('+43 1 234567');
    await confirm(page);
    await expect(page.getByRole('row', { name })).toBeVisible();
  }
  await page.getByRole('row', { name: /IT-Betrieb/ }).getByRole('button', { name: 'Bearbeiten' }).click();
  await dialog(page).getByLabel('Notiz').fill('Rund um die Uhr');
  await checkA11y(page, 'contact dialog');
  await confirm(page);
  await expect(page.getByRole('row', { name: /Rund um die Uhr/ })).toBeVisible();
  await page.getByLabel('Zuständige filtern').fill('anna');
  await expect(page.getByRole('row', { name: /IT-Betrieb/ })).toBeHidden();
  await checkA11y(page, 'contacts');

  // a server by hand
  await menu(page, 'Server');
  await page.getByRole('button', { name: 'Server anlegen' }).click();
  await dialog(page).getByLabel('Adresse').fill('kein gültiger Name');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('gültigen DNS-Namen');
  await dialog(page).getByLabel('Adresse').fill('10.1.5.20');
  await dialog(page).getByLabel('Name', { exact: true }).fill('db1');
  await dialog(page).getByLabel('Schlagworte').fill('Postgres, produktiv');
  await dialog(page).getByLabel('Kunden').check();
  await checkA11y(page, 'server dialog');
  await confirm(page);
  await h1(page, 'db1');
  await expect(page.getByRole('link', { name: 'Datenbanken (10.1.5.0/24)' })).toBeVisible();

  // many from a list: checked first, nothing is saved with an error in it
  await page.getByRole('link', { name: 'Zur Serverliste' }).click();
  await page.getByRole('button', { name: 'Liste importieren' }).click();
  const lines = Array.from({ length: 60 }, (_, i) => `10.2.0.${i + 1}; web${i + 1}; php`);
  await dialog(page).getByLabel('Server, einer pro Zeile').fill([...lines, '10.1.5.20', 'falsch !'].join('\n'));
  await dialog(page).getByLabel('Schlagworte für alle neuen Server').fill('import');
  await dialog(page).getByRole('button', { name: 'Prüfen' }).click();
  await expect(dialog(page).getByRole('status')).toHaveText('60 neu, 1 schon vorhanden, 1 mit Fehler.');
  await expect(dialog(page).getByRole('row').nth(1)).toContainText('gültigen DNS-Namen'); // mistakes first
  await expect(dialog(page).getByRole('button', { name: 'Importieren' })).toBeHidden();
  await checkA11y(page, 'import with an error');
  await dialog(page).getByLabel('Server, einer pro Zeile').fill([...lines, '10.1.5.20'].join('\n'));
  await dialog(page).getByRole('button', { name: 'Prüfen' }).click();
  await confirm(page, 'Importieren');
  await count(page, '61 Server · Seite 1 von 2');

  // natural order, sorting, turning pages; the address keeps the view
  await expect(names(page).nth(0)).toHaveText('db1');
  await expect(names(page).nth(2)).toHaveText('web2');
  await page.getByRole('button', { name: 'Name', exact: true }).click();
  await expect(names(page).nth(0)).toHaveText('web60');
  await expect(page.getByRole('columnheader', { name: 'Name' })).toHaveAttribute('aria-sort', 'descending');
  await expect(page.getByRole('button', { name: 'Name', exact: true })).toBeFocused();
  await page.getByRole('button', { name: 'Nächste Seite' }).click();
  await count(page, '61 Server · Seite 2 von 2');
  await expect(page.locator('.count')).toBeFocused();
  await checkA11y(page, 'servers');
  await page.reload();
  await count(page, '61 Server · Seite 2 von 2');
  await expect(names(page).last()).toHaveText('db1');

  // filter
  await page.getByLabel('Suche').fill('web1 10.2');
  await count(page, '11 Server');
  await expect(page).toHaveURL(/q=web1\+10\.2/);
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await expect(page.getByLabel('Suche')).toBeFocused();
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'Büro (10.1.0.0/16)' });
  await count(page, '1 Server');
  await page.getByRole('combobox', { name: 'Netz' }).selectOption({ label: 'In keinem Netz' });
  await count(page, '60 Server · Seite 1 von 2');
  await page.getByRole('combobox', { name: 'Schlagwort' }).selectOption('postgres');
  await expect(page.getByText('Kein Server passt zu diesem Filter.')).toBeVisible();
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.getByRole('combobox', { name: 'Listen' }).selectOption({ label: 'Kunden' });
  await count(page, '1 Server');
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();

  // how the list looks: cards, columns, size of a page; kept on the device
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Ansicht').selectOption('cards');
  await page.getByLabel('Server pro Seite').selectOption('25');
  await page.getByLabel('Sortieren nach').selectOption({ label: 'Name, A bis Z' });
  await page.getByRole('group', { name: 'Spalten' }).getByLabel('Kommentare').uncheck();
  await count(page, '61 Server · Seite 1 von 3');
  await expect(page.locator('main .cards > li')).toHaveCount(25);
  await checkA11y(page, 'servers as cards');
  await page.reload();
  await expect(page.locator('main .cards > li')).toHaveCount(25);
  await expect(page.locator('main .cards dt').filter({ hasText: 'Kommentare' })).toHaveCount(0);
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Ansicht').selectOption('table');

  // several at once
  await page.getByLabel('Suche').fill('web2');
  await count(page, '11 Server');
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await expect(page.getByText('11 Server ausgewählt')).toBeVisible();
  await page.getByLabel('web20 auswählen').uncheck();
  await expect(page.getByText('10 Server ausgewählt')).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0)); // otherwise the bar at the top may cover a part of a box
  await checkA11y(page, 'servers selected');
  await page.getByRole('button', { name: 'Schlagworte ändern' }).click();
  await dialog(page).getByLabel('Hinzufügen').fill('alt');
  await dialog(page).getByRole('group', { name: 'Entfernen' }).getByLabel('php').check();
  await checkA11y(page, 'tags of several servers');
  await confirm(page);
  await page.getByRole('combobox', { name: 'Schlagwort' }).selectOption('alt');
  await count(page, '10 Server');
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'Listen ändern' }).click();
  await dialog(page).getByRole('group', { name: 'Auf diese Listen setzen' }).getByLabel('Kunden').check();
  await confirm(page);
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'In den Papierkorb' }).click();
  await checkA11y(page, 'trash question');
  await confirm(page, 'In den Papierkorb');
  await expect(page.getByText('Kein Server passt zu diesem Filter.')).toBeVisible();
  await page.goto('/#/hosts');
  await count(page, '51 Server · Seite 1 von 3');
  await page.getByLabel('Papierkorb zeigen').check();
  await count(page, '10 Server');
  await page.getByLabel('web2 auswählen').check();
  await page.getByRole('button', { name: 'Wiederherstellen' }).click();
  await count(page, '9 Server');
  await checkA11y(page, 'trash');
  await page.getByRole('link', { name: 'web21' }).click();
  await expect(page.getByText('Im Papierkorb seit')).toBeVisible();
  await page.getByRole('button', { name: 'Wiederherstellen' }).click();
  await expect(page.getByRole('button', { name: 'In den Papierkorb' })).toBeVisible();

  // export with the filter
  await page.goto('/#/hosts?q=db1');
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Als CSV exportieren' }).click();
  expect((await file).suggestedFilename()).toBe('serverinventar-server.csv');
});

test('comments, responsible people and rights for one area', async ({ page, browser }) => {
  await loginByCommand(page, 'admin@example.com');
  await expect(page.locator('.tile').filter({ hasText: 'Zuständigkeit ungeklärt' })).toContainText('53');
  await checkA11y(page, 'overview');
  await page.getByRole('link', { name: 'Zuständigkeit ungeklärt' }).click();
  await expect(page.getByRole('combobox', { name: 'Zuständig' })).toHaveValue('none');

  // comments: on the server and on one of its details, with earlier versions
  await page.goto('/#/hosts?q=db1');
  await page.getByRole('link', { name: 'db1' }).click();
  await h1(page, 'db1');
  await page.getByRole('button', { name: 'Kommentieren zu Adresse' }).click();
  await dialog(page).getByLabel(/^Kommentar/).fill('Wechselt im März');
  await checkA11y(page, 'comment dialog');
  await confirm(page);
  await expect(page.locator('.facts dd').filter({ hasText: 'Wechselt im März' })).toContainText('10.1.5.20');
  await page.getByRole('button', { name: 'Kommentieren', exact: true }).click();
  await dialog(page).getByLabel(/^Kommentar/).fill('Hier läuft die Buchhaltung.\nBitte nicht neu starten.');
  await confirm(page);
  await page.getByRole('button', { name: /Bearbeiten Hier läuft/ }).click();
  await dialog(page).getByLabel(/^Kommentar/).fill('Hier läuft die Lohnverrechnung.');
  await confirm(page);
  await expect(page.getByText('geändert von Ada Admin')).toBeVisible();
  await page.getByRole('button', { name: /Frühere Fassungen \(1\)/ }).click();
  await expect(dialog(page)).toContainText('Bitte nicht neu starten.');
  await checkA11y(page, 'earlier versions');
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();
  await page.getByRole('button', { name: 'Löschen Wechselt im März' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Wechselt im März')).toHaveCount(0);

  // responsible: from the network, then more precise at the server
  await expect(page.getByText('Niemand eingetragen')).toHaveCount(3);
  await page.getByRole('link', { name: 'Datenbanken (10.1.5.0/24)' }).click();
  await h1(page, 'Datenbanken');
  await page.getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await expect(dialog(page).getByLabel('Aufgabe')).toBeFocused();
  await dialog(page).getByLabel('Person oder Stelle').selectOption({ label: 'IT-Betrieb' });
  await checkA11y(page, 'responsible dialog');
  await confirm(page);
  await expect(page.locator('main')).toContainText('IT-Betrieb (Stelle)');
  await page.getByRole('button', { name: 'Kommentieren', exact: true }).click();
  await dialog(page).getByLabel(/^Kommentar/).fill('Nur Datenbanken');
  await confirm(page);
  await checkA11y(page, 'network');
  await page.getByRole('link', { name: '1 Server von Datenbanken' }).click();
  await page.getByRole('link', { name: 'db1' }).click();
  await expect(page.getByText('vom Netz Datenbanken')).toBeVisible();
  await page.getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await dialog(page).getByLabel('Aufgabe').selectOption({ label: 'Datenschutz' });
  await dialog(page).getByLabel('Person oder Stelle').selectOption({ label: 'Anna Berger (anna@example.com)' });
  await confirm(page);
  await expect(page.getByRole('link', { name: 'anna@example.com' })).toHaveAttribute('href', 'mailto:anna@example.com');
  await checkA11y(page, 'server');

  // a list too: responsible people, comment, deleting
  await page.getByRole('link', { name: 'Kunden' }).click();
  await h1(page, 'Kunden');
  await page.getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await dialog(page).getByLabel('Person oder Stelle').selectOption({ label: 'IT-Betrieb' });
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await dialog(page).getByRole('button', { name: 'Entfernen' }).last().click();
  await expect(dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' })).toBeFocused();
  await confirm(page);
  await page.getByRole('button', { name: 'Kommentieren', exact: true }).click();
  await dialog(page).getByLabel(/^Kommentar/).fill('Alle Kundenserver');
  await confirm(page);
  await page.getByRole('button', { name: 'Bearbeiten', exact: true }).click();
  await dialog(page).getByLabel('Beschreibung').fill('Vertrag bis 2028');
  await confirm(page);
  await expect(page.getByText('Vertrag bis 2028')).toBeVisible();
  const listURL = page.url();

  // a contact in use: somebody takes over
  await menu(page, 'Zuständige');
  const it = page.getByRole('row', { name: /IT-Betrieb/ });
  await it.getByRole('button', { name: 'Löschen' }).click();
  await dialog(page).getByRole('button', { name: 'Löschen' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('wer übernimmt');
  await dialog(page).getByLabel('Nachfolge').selectOption({ label: 'Anna Berger (anna@example.com)' });
  await checkA11y(page, 'successor');
  await confirm(page, 'Löschen');
  await expect(it).toHaveCount(0);
  await page.getByRole('link', { name: 'Server zeigen' }).click();
  await expect(page.locator('.count')).toContainText('Server');

  // rights for one network only
  await page.goto('/#/admin/roles');
  await page.getByRole('button', { name: 'Rolle anlegen' }).click();
  await dialog(page).getByLabel(/^Name/).fill('Datenbank-Team');
  for (const p of ['Server, Netze und Listen ansehen', 'Kommentare schreiben und eigene ändern']) await dialog(page).getByLabel(p).check();
  await confirm(page);
  await page.goto('/#/admin/users');
  await page.getByRole('button', { name: 'Benutzer anlegen' }).click();
  await dialog(page).getByLabel('E-Mail-Adresse').fill('dora@example.com');
  await dialog(page).getByLabel('Name', { exact: true }).fill('Dora');
  await confirm(page);
  await menu(page, 'Netze');
  await page.getByRole('link', { name: 'Datenbanken', exact: true }).click();
  await page.getByRole('button', { name: 'Rechte ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await dialog(page).getByLabel('Person oder Gruppe').selectOption({ label: 'Dora (dora@example.com)' });
  await dialog(page).getByLabel('Rolle').selectOption({ label: 'Datenbank-Team' });
  await checkA11y(page, 'rights dialog');
  await confirm(page);
  await expect(page.getByText('Dora (dora@example.com): Datenbank-Team')).toBeVisible();

  // the same at a server and a list; and changing what is entered at a network and a server
  await page.getByRole('button', { name: 'Bearbeiten', exact: true }).click();
  await dialog(page).getByLabel('Beschreibung').fill('Nur für Datenbanken');
  await confirm(page);
  await expect(page.locator('.facts').first()).toContainText('Nur für Datenbanken');
  await page.getByRole('link', { name: '1 Server von Datenbanken' }).click();
  await page.getByRole('link', { name: 'db1' }).click();
  await page.getByRole('button', { name: 'Bearbeiten', exact: true }).click();
  await dialog(page).getByLabel('Beschreibung').fill('Hauptdatenbank');
  await confirm(page);
  await expect(page.locator('.facts').first()).toContainText('Hauptdatenbank');
  await page.getByRole('button', { name: 'Rechte ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click();
  await dialog(page).getByLabel('Person oder Gruppe').selectOption({ label: 'Dora (dora@example.com)' });
  await confirm(page);
  await expect(page.getByText('Dora (dora@example.com): Datenbank-Team')).toBeVisible();
  await page.goto('/' + new URL(listURL).hash);
  await expect(page.getByText('Vertrag bis 2028')).toBeVisible(); // the page before has the same button
  await page.getByRole('button', { name: 'Rechte ändern' }).click();
  await dialog(page).getByRole('button', { name: 'Eintrag hinzufügen' }).click(); // left empty: counts as no entry
  await saves(page, listURL.replace(/.*#/, '') + '/access', () => confirm(page));
  await expect(page.getByText('Niemand hat eine Rolle nur hierfür.')).toBeVisible();

  const dora = await newPage(browser);
  await loginByCommand(dora, 'dora@example.com');
  await dora.getByRole('dialog', { name: 'Mitteilungen erlauben?' }).getByRole('button', { name: 'Nein, danke' }).click({ timeout: 2000 }).catch(() => {});
  await menu(dora, 'Server');
  await count(dora, '1 Server');
  await expect(dora.getByRole('button', { name: 'Server anlegen' })).toHaveCount(0);
  await dora.getByRole('link', { name: 'db1' }).click();
  await expect(dora.getByText('Eingetragen (Name nur mit eigenem Recht sichtbar)').first()).toBeVisible();
  await expect(dora.getByText('Anna Berger')).toHaveCount(0);
  await expect(dora.getByRole('button', { name: 'Kommentieren', exact: true })).toBeVisible();
  await expect(dora.getByRole('button', { name: 'Bearbeiten', exact: true })).toHaveCount(0);
  await checkA11y(dora, 'server with limited rights');
  await dora.goto('/' + new URL(listURL).hash);
  await expect(dora.getByRole('alert')).toBeVisible(); // as if it did not exist
  await dora.goto('/#/contacts');
  await expect(dora.getByRole('alert')).toContainText('Recht');
  await dora.context().close();

  // delete the list and a network: the servers stay
  await page.goto('/' + new URL(listURL).hash);
  await page.getByRole('button', { name: 'Löschen', exact: true }).click();
  await confirm(page, 'Löschen');
  await h1(page, 'Listen');
  await expect(page.getByText('Es gibt noch keine Listen')).toBeVisible();
  await menu(page, 'Netze');
  await page.getByRole('link', { name: 'Büro' }).first().click();
  await page.getByRole('button', { name: 'Löschen', exact: true }).click();
  await confirm(page, 'Löschen');
  await h1(page, 'Netze');
  await expect(page.getByRole('row', { name: /Datenbanken/ })).toBeVisible();

  // the change log names what was changed
  await page.goto('/#/admin/audit');
  await page.getByLabel('Bereich', { exact: true }).selectOption({ label: 'Kommentare' });
  await page.getByRole('button', { name: 'Anzeigen' }).first().click();
  await expect(page.getByRole('row', { name: /Kommentar geändert db1/ })).toBeVisible();
});

test('inventory on a small screen and in English', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await page.setViewportSize({ width: 320, height: 640 });
  const noOverflow = async (name) => {
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
    expect(overflow, `horizontal scrolling on ${name}`).toBe(false);
  };
  for (const name of ['Server', 'Netze', 'Listen', 'Zuständige', 'Übersicht']) { await menu(page, name); await noOverflow(name); }
  await page.goto('/#/hosts?q=db1');
  await page.getByRole('link', { name: 'db1' }).click();
  await noOverflow('db1');
  await page.emulateMedia({ colorScheme: 'dark' });
  await checkA11y(page, 'server on a small screen, dark');
  await page.goto('/#/hosts');
  await page.evaluate(() => localStorage.setItem('si-hosts-view', 'cards'));
  await page.reload();
  await expect(page.locator('main .cards > li').first()).toBeVisible();
  await noOverflow('cards');
  await checkA11y(page, 'cards on a small screen, dark');
  // a slow page that comes while the next one is loading does not stay in its place
  await page.route(/\/api\/v1\/me\/passkeys$/, async (r) => { await new Promise(f => setTimeout(f, 500)); await r.continue(); });
  await page.route(/\/api\/v1\/hosts\?/, async (r) => { await new Promise(f => setTimeout(f, 1200)); await r.continue(); });
  await page.evaluate(() => { location.hash = '#/profile'; setTimeout(() => { location.hash = '#/hosts'; }, 100); });
  await page.waitForTimeout(900); // the profile has been drawn by now
  await expect(page.locator('.count')).toContainText('Server');
  await page.unrouteAll({ behavior: 'wait' });
  // English
  await menu(page, 'Profil');
  await page.getByRole('button', { name: 'Deine Angaben' }).click();
  await page.getByLabel('Sprache').selectOption('en');
  await saves(page, '/me', () => page.locator('form').filter({ has: page.getByLabel('Sprache') }).getByRole('button', { name: 'Speichern' }).click());
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  await page.goto('/#/hosts');
  await expect(page.locator('.count')).toContainText('servers');
  await checkA11y(page, 'servers en');
  // back to German for the tests after this one
  await menu(page, 'Profile');
  await expect(page.getByRole('button', { name: 'Your details' })).toHaveAttribute('aria-expanded', 'true'); // still open
  await page.getByLabel('Language').selectOption('de');
  await saves(page, '/me', () => page.locator('form').filter({ has: page.getByLabel('Language') }).getByRole('button', { name: 'Save' }).click());
  await expect(page.locator('html')).toHaveAttribute('lang', 'de');
});
