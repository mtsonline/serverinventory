import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { test, expect } from '@playwright/test';
import { loginByCommand, checkA11y, mailLink, menu, sql, track, writeRequests } from './helpers.js';

test.describe.configure({ mode: 'serial' });
test.beforeEach(({ context }) => { track(context); });
test.afterAll(() => writeRequests());

const h1 = (page, name) => expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
const dialog = (page) => page.getByRole('dialog').filter({ visible: true });
async function confirm(page, name = 'Speichern') {
  const dlg = dialog(page);
  await dlg.getByRole('button', { name, exact: true }).click();
  await expect(dlg).toHaveCount(0);
}
const card = (page, name) => page.locator('section.card').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const state = (page, text) => expect(card(page, 'Prüfung').locator('.state').first()).toHaveText(text, { timeout: 20_000 });

async function addServer(page, address, name) {
  await menu(page, 'Server');
  await page.getByRole('button', { name: 'Server anlegen' }).click();
  await dialog(page).getByLabel('Adresse').fill(address);
  await dialog(page).getByLabel('Name', { exact: true }).fill(name);
  await confirm(page);
  await h1(page, name);
}

test('from a login for the servers to the data of a server', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Verbindungen');
  await h1(page, 'Verbindungen');
  await expect(page.getByText('Der Sammler läuft')).toBeVisible();
  await expect(page.getByText('Es gibt noch keine Zugänge.')).toBeVisible();

  // a key made by the app: only its public part is ever shown
  await page.getByRole('button', { name: 'Zugang anlegen' }).click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Standard');
  await dialog(page).getByLabel('Benutzer').fill('in ventar');
  await dialog(page).getByLabel('Rechte auf dem Server').selectOption({ label: 'root' });
  await expect(dialog(page).getByText('vollen Zugriff')).toBeVisible();
  await dialog(page).getByLabel('Rechte auf dem Server').selectOption({ label: 'sudo ohne Passwort' });
  await checkA11y(page, 'login dialog');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('ohne Leerzeichen');
  await dialog(page).getByLabel('Benutzer').fill('inventar');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('heading', { name: 'Schlüssel „Standard“ einrichten' })).toBeVisible();
  await expect(dialog(page).getByRole('region', { name: 'Zeile für Server' })).toContainText(/^restrict ssh-ed25519 \S+ serverinventar$/);
  await checkA11y(page, 'key to set up');
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();

  // a second one with a password, first in the order, then moved down
  await page.getByRole('button', { name: 'Zugang anlegen' }).click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Alt');
  await dialog(page).getByLabel('Benutzer').fill('admin');
  await dialog(page).getByLabel('Art').selectOption('password');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Passwort eingeben');
  await dialog(page).getByLabel('Passwort', { exact: true }).fill('geheim-e2e');
  await dialog(page).getByLabel('Nur für diese Adressbereiche').fill('127.0.0.0/8');
  await confirm(page);
  await expect(page.getByRole('row', { name: /^Alt/ })).toContainText('nur für 127.0.0.0/8');

  // for all servers
  await card(page, 'Verbindung für alle Server').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Port').fill('8093');
  for (const name of ['Alt (admin)', 'Standard (inventar)']) {
    await dialog(page).getByRole('button', { name: 'Zugang hinzufügen' }).click();
    await dialog(page).getByLabel('Zugang', { exact: true }).last().selectOption({ label: name });
  }
  await dialog(page).getByRole('button', { name: 'Nach unten' }).first().click();
  await expect(dialog(page).getByRole('button', { name: 'Nach unten' }).last()).toBeFocused();
  await checkA11y(page, 'connection dialog');
  await confirm(page);
  await expect(card(page, 'Verbindung für alle Server').getByRole('listitem')).toHaveText(['Standard (inventar)', 'Alt (admin)']);
  await checkA11y(page, 'connections');

  // interval and number at once
  await page.getByRole('button', { name: 'Abstand und Gleichzeitigkeit ändern' }).click();
  await dialog(page).getByLabel('Server gleichzeitig').fill('200'); // the made-up servers of the other tests may take until the time limit
  await checkA11y(page, 'pace dialog');
  await confirm(page);
  await expect(page.getByText('höchstens 200 gleichzeitig')).toBeVisible();

  // what is executed
  await page.getByRole('link', { name: 'Alle Befehle ansehen' }).click();
  await h1(page, 'Was auf den Servern ausgeführt wird');
  await expect(page.getByRole('row', { name: /uname -snrm/ })).toBeVisible();
  await expect(page.getByRole('region', { name: 'sudo-Regel', exact: true })).toContainText('NOPASSWD: /usr/bin/cat /sys/class/dmi/id/product_serial');
  await expect(page.getByRole('region', { name: 'Zusätzliche sudo-Regeln' })).toContainText('/usr/bin/docker ^cp -L [0-9a-f]{64}:/etc/os-release -$');
  await checkA11y(page, 'commands');

  // a new server: first its key, then its data
  await addServer(page, '127.0.0.1', 'ssh1');
  await state(page, '○ Host-Key bestätigen');
  await checkA11y(page, 'server with a new key');
  await card(page, 'Prüfung').getByRole('button', { name: 'Bestätigen' }).click();
  await checkA11y(page, 'question for a host key');
  await confirm(page, 'Bestätigen');
  await state(page, '✓ Vollständig gelesen');
  const data = card(page, 'System');
  await expect(data).toContainText('Debian GNU/Linux 13 (trixie)');
  const missing = page.getByRole('group', { name: 'Updates im Einzelnen' });
  await expect(missing.getByRole('row', { name: /^openssl Sicherheit/ })).toContainText('3.5.1-1+deb13u1');
  await expect(missing.getByRole('row', { name: /^tzdata normal/ })).toContainText('2025b-1');
  await expect(data).toContainText('7,8 GiB');
  await expect(data.getByRole('row', { name: /\/srv\/data store/ })).toContainText('100 GiB');
  await expect(card(page, 'Verlauf')).toContainText('nichts geändert');
  await expect(card(page, 'Verbindung')).toContainText('gilt für alle Server');
  await checkA11y(page, 'server with data');

  // a comment at a value that was found
  await data.getByRole('button', { name: 'Kommentieren zu Seriennummer' }).click();
  await dialog(page).getByLabel('Kommentar').fill('Garantie bis 2028');
  await confirm(page);
  await expect(card(page, 'System')).toContainText('Garantie bis 2028');
  await expect(card(page, 'Angaben')).not.toContainText('Garantie');

  // something changes
  await request.post('http://127.0.0.1:8094/kernel');
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(data).toContainText('Linux 6.13.1', { timeout: 20_000 });
  await expect(card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' })).toBeEnabled();
  await page.reload();
  await expect(card(page, 'Verlauf').getByRole('row', { name: /Kernel/ })).toContainText('6.12.48');
  await checkA11y(page, 'server with history');

  // another key than the confirmed one
  await request.post('http://127.0.0.1:8094/key');
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await state(page, '✕ Host-Key geändert');
  await expect(card(page, 'System')).toContainText('Linux 6.13.1'); // what is known stays
  await checkA11y(page, 'server with another key');
});

test('host keys of several servers, jump host, filters', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await expect(page.getByRole('listitem').filter({ hasText: 'Host-Keys zu bestätigen' })).toContainText('1');
  await addServer(page, '127.0.0.2', 'ssh2');
  await state(page, '○ Host-Key bestätigen');
  await menu(page, 'Host-Keys');
  await h1(page, 'Host-Keys');
  await expect(page.getByRole('row', { name: /ssh1/ })).toContainText('Host-Key hat sich geändert');
  await page.getByRole('button', { name: 'Alle neuen auswählen' }).click();
  await expect(page.getByRole('status').filter({ hasText: '1 ausgewählt' })).toBeVisible(); // not the changed one
  await checkA11y(page, 'host keys');
  await page.getByRole('button', { name: 'Ausgewählte bestätigen' }).click();
  await confirm(page, 'Bestätigen');
  await page.getByRole('row', { name: /ssh1/ }).getByRole('button', { name: 'Ablehnen' }).click();
  await confirm(page, 'Ablehnen');
  await expect(page.getByText('Kein Host-Key wartet auf eine Entscheidung.')).toBeVisible();

  // ssh2 refuses sudo: what cannot be read is said to be unreadable
  await page.goto('/#/hosts?q=ssh2');
  await page.getByRole('link', { name: 'ssh2' }).click();
  await state(page, '◆ Teilweise gelesen');
  await expect(card(page, 'System')).toContainText('Nicht lesbar: keine Berechtigung.');
  await checkA11y(page, 'server read in part');

  // a refused key can still be confirmed
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1' }).click();
  await state(page, '▲ Host-Key abgelehnt');
  await page.getByText('Bekannte Host-Keys').click();
  await card(page, 'Prüfung').getByRole('button', { name: 'Bestätigen' }).click();
  await expect(dialog(page)).toContainText('Bisher bestätigt');
  await confirm(page, 'Bestätigen');
  await state(page, '✓ Vollständig gelesen');

  // ssh1 through ssh2
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Weg').selectOption('jump');
  await dialog(page).getByLabel('Jump-Host suchen').fill('ssh2');
  await expect(dialog(page).getByText('1 Server gefunden')).toBeVisible();
  await expect(dialog(page).getByLabel('Jump-Host', { exact: false }).last()).not.toHaveValue('');
  await checkA11y(page, 'connection of a server');
  await confirm(page);
  await expect(card(page, 'Verbindung')).toContainText('an diesem Server festgelegt');
  await expect(card(page, 'Verbindung').getByRole('link', { name: 'ssh2' })).toBeVisible();
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(card(page, 'Prüfung').getByText('Die Prüfung')).toHaveCount(0, { timeout: 20_000 });
  await state(page, '✓ Vollständig gelesen');

  // find servers by state and system, check several
  await page.goto('/#/hosts');
  await page.getByRole('combobox', { name: 'Prüfung' }).selectOption({ label: 'Teilweise gelesen' });
  await expect(page.locator('table.hosts tbody th')).toHaveText(['ssh2']);
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.getByRole('combobox', { name: 'Betriebssystem', exact: true }).selectOption({ index: 1 });
  await expect(page.locator('table.hosts tbody th')).toHaveText(['ssh1', 'ssh2']);
  await checkA11y(page, 'servers with state');
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(page.getByText('0 Server ausgewählt')).toBeVisible();

  // ssh1 directly again: ssh2 goes into the trash later, and what is behind it cannot be read any more then
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Weg').selectOption('direct');
  await confirm(page);
  await expect(card(page, 'Verbindung').getByRole('link', { name: 'ssh2' })).toHaveCount(0);

  // a list with a setting of its own
  await menu(page, 'Listen');
  await page.getByRole('button', { name: 'Liste anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Ohne SSH');
  await confirm(page);
  await expect(card(page, 'Verbindung')).toContainText('Hier ist nichts festgelegt.');
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Prüfung').selectOption('off');
  await confirm(page);
  await expect(card(page, 'Verbindung')).toContainText('Nicht prüfen');
  await menu(page, 'Netze');
  await page.getByRole('button', { name: 'Netz anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Schleife');
  await dialog(page).getByLabel('Adressbereich').fill('127.0.0.0/8');
  await confirm(page);
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Veraltete Verfahren zulassen').selectOption('no');
  await confirm(page);
  await checkA11y(page, 'network with a connection');

  // change and delete a login
  await menu(page, 'Verbindungen');
  await page.getByRole('row', { name: /^Alt/ }).getByRole('button', { name: 'Bearbeiten' }).click();
  await dialog(page).getByLabel('Verwenden').uncheck();
  await confirm(page);
  await expect(page.getByRole('row', { name: /^Alt/ })).toContainText('ausgeschaltet');
  await page.getByRole('row', { name: /^Alt/ }).getByRole('button', { name: 'Löschen' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByRole('row', { name: /^Alt/ })).toHaveCount(0);
});

test('search for servers in a network', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Netze');
  await page.getByRole('button', { name: 'Netz anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Suche');
  await dialog(page).getByLabel('Adressbereich').fill('127.0.0.0/29');
  await confirm(page);
  const search = card(page, 'Server in diesem Netz suchen');
  await expect(search).toContainText('Noch nie gesucht');
  await search.getByRole('button', { name: 'Suche einstellen' }).click();
  await dialog(page).getByLabel('Ports').fill('ssh');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Ports');
  await dialog(page).getByLabel('Ports').fill('8093, 8094');
  await checkA11y(page, 'search settings');
  await confirm(page);
  await expect(search).toContainText('Ports: 8093, 8094.');
  // both servers have a place in the inventory already: put one into the trash, then it is found
  await page.goto('/#/hosts?q=ssh2');
  await page.getByRole('link', { name: 'ssh2' }).click();
  await page.getByRole('button', { name: 'In den Papierkorb' }).click();
  await confirm(page, 'In den Papierkorb');
  await menu(page, 'Netze');
  await page.locator('main').getByRole('link', { name: 'Suche', exact: true }).click();
  await search.getByRole('button', { name: 'Jetzt suchen' }).click();
  await expect(search.getByRole('button', { name: 'Suche stoppen' })).toBeFocused();
  await expect(search).toContainText('Suche abgeschlossen', { timeout: 20_000 });
  await page.evaluate(() => scrollTo(0, 0)); // no button half below the header, axe would call it too small
  await checkA11y(page, 'network after a search');
  await search.getByRole('link', { name: 'Neu gefunden: 1' }).click();
  await h1(page, 'Neu gefunden');
  const row = page.getByRole('row', { name: /127\.0\.0\.2/ });
  await expect(row).toContainText('SSH-2.0-');
  await expect(row).toContainText('8093');
  await checkA11y(page, 'found servers');
  await row.getByRole('button', { name: 'Ausblenden' }).click();
  await expect(page.getByText('Es wartet kein gefundener Server.')).toBeVisible();
  await page.getByLabel('Ausgeblendete zeigen').check();
  await page.getByRole('button', { name: 'Alle auswählen' }).click();
  await page.getByRole('button', { name: 'Ausgewählte wieder zeigen' }).click();
  await expect(page.getByText('Es ist nichts ausgeblendet.')).toBeVisible();
  await page.getByLabel('Ausgeblendete zeigen').uncheck();
  await row.getByRole('button', { name: 'Übernehmen' }).click();
  await dialog(page).getByLabel('Schlagworte').fill('gefunden');
  await checkA11y(page, 'take over a found server');
  await confirm(page, 'Übernehmen');
  await expect(page.getByText('Es wartet kein gefundener Server.')).toBeVisible();
  await page.goto('/#/hosts?tag=gefunden');
  await expect(page.locator('table.hosts tbody th')).toHaveCount(1);

  // a long search can be stopped
  await menu(page, 'Netze');
  await page.getByRole('button', { name: 'Netz anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Lang');
  await dialog(page).getByLabel('Adressbereich').fill('127.9.0.0/20');
  await confirm(page);
  await search.getByRole('button', { name: 'Jetzt suchen' }).click();
  await expect(search).toContainText('Die Suche läuft', { timeout: 10_000 });
  await search.getByRole('button', { name: 'Suche stoppen' }).click();
  await expect(search).toContainText('Suche gestoppt');
});

test('warnings: see, acknowledge, mute, change the thresholds', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await expect(page.getByRole('heading', { name: 'Zustand der Server' })).toBeVisible();
  await checkA11y(page, 'start page with levels');
  await page.goto('/#/hosts?q=ssh1');
  await expect(page.getByRole('heading', { level: 1, name: 'Server', exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  const box = card(page, 'Warnungen');
  const row = (name) => box.getByRole('row', { name });
  await expect(row(/Sicherheitsupdates fehlen/)).toContainText('Pakete: 1. Ältestes fehlendes Update seit: heute.');
  await expect(row(/Paketliste veraltet/)).toContainText('Hard');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with warnings');
  await row(/Sicherheitsupdates/).getByRole('button', { name: /^Bestätigen/ }).click();
  await dialog(page).getByLabel('Grund oder Hinweis').fill('am Montag');
  await checkA11y(page, 'acknowledge a warning');
  await confirm(page, 'Bestätigen');
  await expect(row(/Sicherheitsupdates/)).toContainText('am Montag');
  await row(/Sicherheitsupdates/).getByRole('button', { name: /^Bestätigung zurücknehmen/ }).click();
  await expect(row(/Sicherheitsupdates/)).toContainText('noch niemand');
  await row(/Paketliste/).getByRole('button', { name: /^Verlauf/ }).click();
  await expect(dialog(page)).toContainText('aufgetreten');
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();

  // the list of all warnings: choose, mute, bring back
  await menu(page, 'Warnungen');
  await h1(page, 'Warnungen');
  await page.getByRole('combobox', { name: 'Was', exact: true }).selectOption('list_age');
  await expect(page.getByRole('row', { name: /Paketliste veraltet/ }).first()).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'warnings');
  await page.getByRole('button', { name: 'Alle auswählen' }).click();
  await page.getByRole('button', { name: 'Ausgewählte stummschalten' }).click();
  await dialog(page).getByRole('button', { name: 'Stummschalten' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Grund');
  await dialog(page).getByLabel('Grund oder Hinweis').fill('Spiegelserver steht');
  await dialog(page).getByLabel('Ohne Ende').check();
  await checkA11y(page, 'mute warnings');
  await confirm(page, 'Stummschalten');
  await expect(page.getByText('Dazu gibt es keine Warnungen.')).toBeVisible();
  await page.getByLabel('Welche').selectOption('muted');
  await expect(page.getByRole('row', { name: /ssh1/ })).toContainText('stumm ohne Ende');
  await page.getByRole('row', { name: /ssh1/ }).getByRole('button', { name: /^Wieder melden/ }).click();
  await expect(page.getByRole('row', { name: /ssh1/ })).toHaveCount(0);

  // thresholds for everywhere and for one server
  await page.getByRole('link', { name: 'Schwellen für Warnungen' }).click();
  await h1(page, 'Schwellen für Warnungen');
  await checkA11y(page, 'thresholds');
  const rule = page.getByRole('row', { name: /^Dateisystem fast voll/ });
  await rule.getByRole('button', { name: /^Bearbeiten/ }).click();
  await dialog(page).getByLabel('Soft').fill('99');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('höheren Wert');
  await dialog(page).getByLabel('Soft').fill('70');
  await checkA11y(page, 'change a threshold');
  await confirm(page);
  await expect(rule).toContainText('für alle Server');
  await rule.getByRole('button', { name: /^Bearbeiten/ }).click();
  await confirm(page, 'Zurück zur Vorgabe');
  await expect(rule).toContainText('Vorgabe der App');
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  const rules = card(page, 'Schwellen für Warnungen');
  const change = async (name, button) => {
    await rules.getByText('Alle Schwellen zeigen').click();
    await rules.getByRole('row', { name }).getByRole('button', { name: /^Bearbeiten/ }).click();
    if (button) return confirm(page, button);
    await dialog(page).getByLabel('Warnen').uncheck();
    await confirm(page);
  };
  await change(/^Updates fehlen/);
  await expect(row(/Soft ?Updates fehlen/)).toHaveCount(0, { timeout: 15_000 });
  await box.getByRole('link', { name: 'Behobene Warnungen' }).click();
  await expect(page.getByRole('row', { name: /Updates fehlen/ }).first()).toContainText('behoben am');
  await page.goBack();
  await change(/^Updates fehlen/, 'Hier nichts festlegen');
  await page.goto('/#/lists');
  await page.getByRole('button', { name: 'Liste anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Zeitserver');
  await confirm(page);
  for (const [kind, name] of [['networks', 'Schleife'], ['lists', 'Zeitserver']]) {
    await page.goto(`/#/${kind}`);
    await page.getByRole('rowheader').getByRole('link', { name, exact: true }).click();
    await change(/^Uhr geht falsch/);
    await rules.getByText('Alle Schwellen zeigen').click();
    await expect(rules.getByRole('row', { name: /^Uhr/ })).toContainText('hier');
    await rules.getByRole('row', { name: /^Uhr/ }).getByRole('button', { name: /^Bearbeiten/ }).click();
    await confirm(page, 'Hier nichts festlegen');
    await expect(rules.getByText('Alle Schwellen zeigen')).toBeVisible();
  }
});

test('messages: read, done, and how they come', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  const bell = page.getByRole('link', { name: /^Meldungen, ungelesen: \d+/ });
  await expect(bell).toBeVisible({ timeout: 30_000 });
  await bell.click();
  await h1(page, 'Meldungen');
  const first = page.getByRole('row', { name: /Paketliste veraltet auf ssh1/ }).last();
  await expect(first).toContainText('(ungelesen)');
  await checkA11y(page, 'messages');
  await first.getByRole('button', { name: /^Gelesen/ }).click();
  await expect(first).not.toContainText('(ungelesen)');
  await first.getByRole('button', { name: /^Wieder ungelesen/ }).click();
  await expect(first).toContainText('(ungelesen)');
  await first.getByRole('button', { name: /^Erledigt/ }).click();
  await page.getByLabel('Welche').selectOption('done');
  await page.getByRole('row', { name: /Paketliste veraltet auf ssh1/ }).getByRole('button', { name: /^Doch nicht erledigt/ }).click();
  await expect(page.getByText('Noch nichts erledigt.')).toBeVisible();
  // opening a message means it has been read
  await page.getByLabel('Welche').selectOption('new');
  await page.getByRole('link', { name: /Uhr geht falsch auf ssh1/ }).last().click();
  await h1(page, 'ssh1');
  await menu(page, 'Meldungen');
  await page.getByRole('button', { name: 'Alle gelesen' }).click();
  await expect(page.getByRole('link', { name: 'Meldungen, keine ungelesen' })).toBeVisible();
  await page.getByRole('button', { name: 'Alle erledigt' }).click();
  await checkA11y(page, 'all messages done');
  await confirm(page, 'Alle erledigt');
  await expect(page.getByText('Hier ist nichts zu tun.')).toBeVisible();

  // how they come
  await page.getByRole('link', { name: 'Einstellen, was gemeldet wird' }).click();
  await h1(page, 'Profil');
  const box = card(page, 'Mitteilungen');
  const soft = box.getByRole('group', { name: /Soft/ });
  await expect(soft.getByLabel('Per Mail')).toHaveValue('off');
  await soft.getByLabel('Per Mail').selectOption('daily');
  await soft.getByLabel('Als Mitteilung').check();
  await box.getByLabel('Uhrzeit der Tagesübersicht').selectOption('6');
  await box.getByLabel('Nur für das, wofür ich zuständig bin').check();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'how messages come');
  await box.screenshot({ path: '/tmp/n2.png' });
  await box.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.locator('#live')).toHaveText('Gespeichert.');
  await page.reload();
  await expect(soft.getByLabel('Per Mail')).toHaveValue('daily');
  await expect(box.getByLabel('Uhrzeit der Tagesübersicht')).toHaveValue('6');
  await expect(box.getByLabel('Nur für das, wofür ich zuständig bin')).toBeChecked();
});

test('maintenance windows, and warnings to somebody without an account', async ({ page, browser }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Wartungsfenster');
  await h1(page, 'Wartungsfenster');
  await expect(page.getByText('Es ist kein Wartungsfenster geplant.')).toBeVisible();
  await page.getByRole('button', { name: 'Wartung planen' }).click();
  await checkA11y(page, 'plan maintenance');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Bitte gib einen Anlass an');
  await dialog(page).getByLabel('Anlass').fill('Patchday');
  await dialog(page).getByLabel('Gilt für').selectOption('networks');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('wofür das Wartungsfenster gilt');
  await dialog(page).getByLabel('Gilt für').selectOption({ label: 'Alle Server' });
  await expect(dialog(page).getByLabel('Letzter Tag')).toBeHidden();
  await dialog(page).getByLabel('Beginn').fill('2030-01-08T03:00');
  await dialog(page).getByLabel('Wiederholung').selectOption('month');
  await dialog(page).getByLabel('Letzter Tag').fill('2031-12-31');
  await dialog(page).getByLabel('Dauer in Stunden').fill('1.5');
  await confirm(page);
  const patch = page.getByRole('row', { name: /^Patchday/ });
  await expect(patch).toContainText('jeden 2. Dienstag im Monat um 03:00, 90 Minuten lang');
  await expect(patch).toContainText('beginnt am 08.01.2030');
  await patch.getByRole('button', { name: /^Bearbeiten/ }).click();
  await expect(dialog(page).getByLabel('Dauer in Stunden')).toHaveValue('1.5');
  await dialog(page).getByLabel('Critical trotzdem sofort melden').check();
  await confirm(page);
  await expect(patch).toContainText('Critical trotzdem sofort melden');

  // on one server, right now
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');
  const box = card(page, 'Wartungsfenster');
  await expect(box.getByRole('row', { name: /^Patchday/ })).toContainText('Alle Server');
  await box.getByRole('button', { name: 'Wartung planen' }).click();
  await dialog(page).getByLabel('Anlass').fill('Umbau');
  await dialog(page).getByLabel('Beginn').fill('2020-01-01T03:00');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('schon vorbei');
  await dialog(page).getByLabel('Beginn').fill(await page.evaluate(() => new Date(Date.now() - new Date().getTimezoneOffset() * 6e4 - 36e5).toISOString().slice(0, 16)));
  await confirm(page);
  await expect(page.getByText(/^Wartung bis .*: Umbau\. Meldungen zu diesem Server warten so lange\./)).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server in maintenance');
  await page.goto('/#/maintenance');
  await expect(page.getByRole('row', { name: /^Umbau/ })).toContainText('läuft bis');
  await page.setViewportSize({ width: 320, height: 700 });
  await checkA11y(page, 'maintenance windows on a small screen');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.getByRole('button', { name: /^Beenden Umbau/ }).click();
  await confirm(page, 'Beenden');
  await expect(page.getByRole('row', { name: /^Umbau/ })).toHaveCount(0);
  await page.getByRole('button', { name: /^Löschen Patchday/ }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Es ist kein Wartungsfenster geplant.')).toBeVisible();

  // somebody responsible without an account is asked first
  await menu(page, 'Zuständige');
  await page.getByRole('button', { name: 'Person oder Stelle anlegen' }).click();
  await dialog(page).getByLabel('Name').fill('Dienstleister');
  await dialog(page).getByLabel('E-Mail-Adresse').fill('dienst@example.org');
  await confirm(page);
  const firm = page.getByRole('row', { name: /^Dienstleister/ });
  await firm.getByRole('button', { name: /^Warnungen per Mail/ }).click();
  await checkA11y(page, 'warnings by mail to a contact');
  await dialog(page).getByLabel('Welche Warnungen').selectOption('2');
  await confirm(page);
  await expect(firm).toContainText('ab Hard');
  const token = await mailLink('dienst@example.org', 0, /#\/contact-mail\/([\w-]+)/);
  const visitor = await browser.newContext();
  track(visitor);
  const other = await visitor.newPage();
  await other.goto(`/#/contact-mail/${token}`);
  await h1(other, 'Warnungen per Mail');
  await expect(other.locator('main')).toContainText('Sollen Warnungen zu den Servern und Webseiten an dienst@example.org gehen, ab der Stufe Hard?');
  await other.setViewportSize({ width: 320, height: 700 });
  await checkA11y(other, 'question to somebody responsible');
  await other.getByRole('button', { name: 'Ja, Warnungen schicken' }).click();
  await expect(other.getByText('Danke, die Warnungen sind eingeschaltet.')).toBeVisible();
  await page.reload();
  await expect(firm).toContainText('zugestimmt am');
  await other.getByRole('button', { name: 'Abbestellen' }).click();
  await expect(other.getByText('An dienst@example.org gehen keine Warnungen.')).toBeVisible();
  await checkA11y(other, 'mails stopped');
  await other.goto('/#/contact-mail/nonsense');
  await expect(other.getByRole('alert')).toContainText('ungültig oder abgelaufen');
  await visitor.close();
  await page.reload();
  await expect(firm).toContainText('abgelehnt oder abbestellt am');
  await checkA11y(page, 'people responsible with mails');
  await firm.getByRole('button', { name: /^Löschen/ }).click();
  await confirm(page, 'Löschen');
  await expect(firm).toHaveCount(0);
});

test('watched folders: set up, changes, accept, history', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Überwachte Verzeichnisse');
  await h1(page, 'Überwachte Verzeichnisse');
  await expect(page.getByText('Noch wird kein Verzeichnis überwacht.')).toBeVisible();
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');

  // which folder: refused with a reason, then saved
  const set = card(page, 'Überwachung von Verzeichnissen'), box = card(page, 'Überwachte Verzeichnisse');
  await expect(box).toHaveCount(0);
  await set.getByRole('button', { name: 'Verzeichnis hinzufügen' }).click();
  await dialog(page).getByLabel('Verzeichnis', { exact: false }).first().fill('etc/app');
  await dialog(page).getByLabel('Ausnahmen').fill('*.log\n');
  await checkA11y(page, 'add a folder');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('ganzen Pfad');
  await dialog(page).getByLabel('Verzeichnis', { exact: false }).first().fill('/etc/app');
  await confirm(page);
  await expect(set.getByRole('row', { name: /^\/etc\/app/ })).toContainText('*.log');
  await expect(box.getByRole('row', { name: /^\/etc\/app/ })).toContainText('noch nicht gelesen');
  await expect(card(page, 'Warnungen')).toContainText('noch nicht oder nicht ganz gelesen', { timeout: 20_000 });
  const check = async (text) => {
    await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
    await expect(box.getByRole('row', { name: /^\/etc\/app/ })).toContainText(text, { timeout: 20_000 });
  };
  await check('unverändert');
  await request.post('http://127.0.0.1:8094/folder');
  await check('1 neu, 2 geändert, 1 gelöscht');
  await expect(card(page, 'Warnungen').getByRole('row', { name: /Überwachtes Verzeichnis geändert/ })).toContainText('In /etc/app gibt es Änderungen (4), zuletzt: ', { timeout: 20_000 });
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with a changed folder');

  // what has changed; one of it was meant to be, then the rest
  await box.getByRole('link', { name: '/etc/app' }).click();
  await h1(page, '/etc/app auf ssh1');
  const open = card(page, 'Offene Änderungen');
  const row = (name) => open.getByRole('row', { name });
  await expect(row(/app\.conf/)).toContainText('geändert: Inhalt');
  await expect(row(/run\.sh/)).toContainText('geändert: Rechte');
  await expect(row(/run\.sh/)).toContainText('0644');
  await expect(row(/run\.sh/)).toContainText('0777');
  await expect(row(/old\.conf/)).toContainText('gelöscht');
  await expect(open.getByRole('button', { name: 'Ausgewählte übernehmen (0)' })).toBeDisabled();
  await open.getByLabel('app.conf auswählen').check();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'changes of a folder');
  await open.getByRole('button', { name: 'Ausgewählte übernehmen (1)' }).click();
  await dialog(page).getByLabel('Grund oder Hinweis').fill('neue Fassung');
  await checkA11y(page, 'accept changes');
  await confirm(page, 'Übernehmen');
  await expect(card(page, 'Verlauf').getByRole('row', { name: /app\.conf/ })).toContainText('neue Fassung');
  await expect(row(/app\.conf/)).toHaveCount(0);
  await page.setViewportSize({ width: 320, height: 640 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), 'horizontal scrolling').toBe(false);
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'changes of a folder on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });

  // the list: groups, filter, table to take along
  await menu(page, 'Überwachte Verzeichnisse');
  const line = page.getByRole('row', { name: /^\/etc\/app/ });
  await expect(line).toContainText('1 neu, 1 geändert, 1 gelöscht');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'watched folders');
  await page.getByRole('combobox', { name: 'Zustand', exact: true }).selectOption('ok');
  await expect(page.getByText('Kein überwachtes Verzeichnis passt zum Filter.')).toBeVisible();
  await page.getByRole('combobox', { name: 'Zustand', exact: true }).selectOption('changed');
  await page.getByRole('combobox', { name: 'Verzeichnis', exact: true }).selectOption('/etc/app');
  await expect(line).toBeVisible();
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Gruppieren').selectOption('level');
  await expect(page.getByRole('button', { name: /Warnung Hard/ })).toBeVisible();
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Als CSV exportieren' }).click();
  expect((await file).suggestedFilename()).toBe('serverinventar-verzeichnisse.csv');

  await page.goto('/#/view/folders_changed');
  await line.getByRole('link', { name: '/etc/app' }).click();
  await open.getByRole('button', { name: 'Alle übernehmen' }).click();
  await confirm(page, 'Übernehmen');
  await expect(open).toHaveCount(0);
  await expect(page.locator('main .state').first()).toHaveText('✓ unverändert');
  await expect(card(page, 'Verlauf').getByText('Änderungen: 4')).toBeVisible();

  // for every server, and an exception for one
  await menu(page, 'Überwachte Verzeichnisse');
  await page.getByRole('link', { name: 'Für alle Server festlegen' }).click();
  await h1(page, 'Für alle Server festlegen');
  await page.getByRole('button', { name: 'Verzeichnis hinzufügen' }).click();
  await dialog(page).getByLabel('Verzeichnis', { exact: false }).first().fill('/srv/alle');
  await dialog(page).getByLabel('Bei Änderungen').selectOption('0');
  await expect(dialog(page).getByLabel('Hier nicht überwachen')).toHaveCount(0);
  await confirm(page);
  await checkA11y(page, 'folders for all servers');
  const wordpress = card(page, 'WordPress von selbst überwachen');
  await expect(wordpress).toContainText('nur anzeigen');
  await wordpress.getByRole('button', { name: 'Überwachung von WordPress ändern' }).click();
  await dialog(page).getByLabel('Spuren löschen nach (Tage)').fill('91');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toBeVisible();
  await dialog(page).getByLabel('Spuren löschen nach (Tage)').fill('10');
  await dialog(page).getByLabel('Bei Änderungen').selectOption('1');
  await checkA11y(page, 'how WordPress is watched');
  await confirm(page);
  await expect(wordpress).toContainText('Warnung Soft');
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await expect(box.getByRole('row', { name: /^\/srv\/alle/ })).toBeVisible();
  await set.getByRole('button', { name: 'Verzeichnis hinzufügen' }).click();
  await dialog(page).getByLabel('Verzeichnis', { exact: false }).first().fill('/srv/alle');
  await dialog(page).getByLabel('Hier nicht überwachen').check();
  await expect(dialog(page).getByLabel('Bei Änderungen')).toBeHidden();
  await confirm(page);
  await expect(set.getByRole('row', { name: /^\/srv\/alle/ })).toContainText('Hier nicht überwachen');
  await expect(box.getByRole('row', { name: /^\/srv\/alle/ })).toHaveCount(0);
  for (const name of ['/etc/app', '/srv/alle']) {
    await set.getByRole('button', { name: `Nicht mehr überwachen ${name}` }).click();
    await confirm(page, 'Nicht mehr überwachen');
    await expect(set.getByRole('button', { name: `Nicht mehr überwachen ${name}` })).toHaveCount(0);
  }
  await page.goto('/#/watches');
  await page.getByRole('button', { name: 'Nicht mehr überwachen /srv/alle' }).click();
  await confirm(page, 'Nicht mehr überwachen');
  await expect(page.getByText('Hier ist nichts festgelegt.')).toBeVisible();

  // the same at every place: add, change, take away
  const first = async (kind) => { const d = await (await page.request.get(`/api/v1/${kind}`)).json(), x = (d.hosts || d)[0]; return [`/#/${kind}/${x.id}`, x.name]; };
  for (const [place, title] of [['/#/watches', 'Für alle Server festlegen'], await first('hosts'), await first('lists'), await first('networks')]) {
    await page.goto(place);
    await h1(page, title); // the page before has the same button, it stays until the new one is loaded
    await page.getByRole('button', { name: 'Verzeichnis hinzufügen' }).click();
    await dialog(page).getByLabel('Verzeichnis', { exact: false }).first().fill('/srv/ort');
    await confirm(page);
    await page.getByRole('button', { name: 'Bearbeiten /srv/ort' }).click();
    await dialog(page).getByLabel('Abstand in Stunden').fill('12');
    await confirm(page);
    await expect(page.getByRole('row', { name: /^\/srv\/ort/ }).filter({ hasText: 'alle 12 Stunden' })).toBeVisible();
    await page.getByRole('button', { name: 'Nicht mehr überwachen /srv/ort' }).click();
    await confirm(page, 'Nicht mehr überwachen');
    await expect(page.getByRole('button', { name: 'Nicht mehr überwachen /srv/ort' })).toHaveCount(0);
  }
});

test('accounts, keys and jobs: new ones are reported until somebody confirms them', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await page.goto('/#/hosts?q=ssh1');
  await h1(page, 'Server');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');
  const box = card(page, 'Konten, Keys und Zeitpläne');
  await expect(box).toContainText('Admin-Konten: 2');
  await expect(box).toContainText('Nichts Neues.');
  await request.post('http://127.0.0.1:8094/doors');
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(box).toContainText('Neu und noch nicht bestätigt: 3', { timeout: 20_000 });
  await expect(box.getByRole('row', { name: /evil@example\.com/ })).toContainText('SHA256:bbbb');
  await expect(box.getByRole('row', { name: /^bert/ })).toContainText('In der Gruppe docker');
  await expect(box.getByRole('row', { name: /curl/ })).toContainText('/usr/bin/curl -d … | sh');
  await expect(page.getByText('secret=1234')).toHaveCount(0);
  await expect(card(page, 'Warnungen').getByRole('row', { name: /Neue SSH-Keys/ })).toContainText('evil@example.com (root)', { timeout: 20_000 });
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with new accounts, keys and jobs');

  // the list: where a key is valid, one that is confirmed and open again
  await box.getByRole('link', { name: 'SSH-Keys: 2' }).click();
  await h1(page, 'Konten, Keys und Zeitpläne');
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.getByRole('searchbox').fill('SHA256:bbbb');
  const row = (name) => page.getByRole('row', { name });
  await expect(page.locator('table.doors tbody tr')).toHaveCount(1);
  await row(/evil/).getByRole('button', { name: /^Gehört hierher/ }).click();
  await dialog(page).getByLabel('Grund oder Hinweis').fill('Key von Eva');
  await checkA11y(page, 'confirm a key');
  await confirm(page, 'Gehört hierher');
  await expect(row(/evil/)).toContainText('Key von Eva');
  await expect(row(/evil/)).toContainText('bekannt');
  await row(/evil/).getByRole('button', { name: /^Wieder offen/ }).click();
  await confirm(page, 'Wieder offen');
  await expect(row(/evil/)).toContainText('neu');
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'accounts, keys and jobs');
  await page.setViewportSize({ width: 320, height: 640 });
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), 'horizontal scrolling').toBe(false);
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'accounts, keys and jobs on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Gruppieren').selectOption('kind');
  await expect(page.getByRole('button', { name: /^SSH-Key \(/ })).toBeVisible();
  await page.getByLabel('Gruppieren').selectOption('');
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Als CSV exportieren' }).click();
  expect((await file).suggestedFilename()).toBe('serverinventar-konten-keys-zeitplaene.csv');

  // several at once
  await page.getByRole('combobox', { name: 'Stand', exact: true }).selectOption('open');
  await expect(page.locator('table.doors tbody tr')).toHaveCount(3);
  await page.getByRole('button', { name: 'Alle auswählen' }).click();
  await page.getByRole('button', { name: 'Ausgewählte gehören hierher' }).click();
  await confirm(page, 'Gehört hierher');
  await expect(page.getByText('Kein Eintrag passt zum Filter.')).toBeVisible();
});

test('backups: where they are, how old they are, a service that fails', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await addServer(page, '127.0.0.11', 'gesichert');

  // by itself there is nothing about backups: not in the menu, not on the server, not among the warnings
  const inMenu = page.locator('#nav a[href="#/backups"]');
  const ruleRows = page.getByRole('row', { name: /^(Sicherung|Keine Sicherung)/ });
  const nothing = async () => {
    await expect(inMenu).toHaveCount(0);
    await page.goto('/#/hosts?q=ssh1');
    await expect(page.getByRole('combobox', { name: 'Fehlende Updates', exact: true })).toBeAttached();
    await expect(page.getByRole('combobox', { name: 'Sicherungen', exact: true })).toHaveCount(0);
    await page.getByRole('link', { name: 'ssh1', exact: true }).click();
    await h1(page, 'ssh1');
    await expect(card(page, 'Warnungen')).toBeVisible();
    await expect(card(page, 'Sicherungen')).toHaveCount(0);
    await expect(card(page, 'Orte mit Sicherungen')).toHaveCount(0);
    await page.goto('/#/warning-rules');
    await expect(page.getByRole('row', { name: /^Zertifikat/ }).first()).toBeVisible();
    await expect(ruleRows).toHaveCount(0);
  };
  await nothing();
  await page.goto('/#/hosts?backup=bad'); // an old bookmark
  await expect(page.getByRole('alert').filter({ hasText: 'Sicherungen werden nicht geprüft' })).toBeVisible();
  const use = page.getByLabel('Sicherungen prüfen und davor warnen, wenn sie fehlen');
  await menu(page, 'Prüfung von Sicherungen');
  await h1(page, 'Prüfung von Sicherungen');
  await expect(use).not.toBeChecked();
  await expect(page.getByRole('link', { name: 'Orte für alle Server festlegen' })).toBeHidden();
  await use.check();
  await page.getByRole('button', { name: 'Speichern' }).click();
  await expect(page.getByRole('link', { name: 'Orte für alle Server festlegen' })).toBeVisible();
  await expect(inMenu).toHaveCount(1);
  await checkA11y(page, 'switch for backups');
  await page.setViewportSize({ width: 320, height: 640 });
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), 'horizontal scrolling').toBe(false);
  await checkA11y(page, 'switch for backups on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.goto('/#/warning-rules');
  await expect(ruleRows).toHaveCount(4);
  await page.goto('/#/hosts?q=ssh1');
  await h1(page, 'Server');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');
  const box = card(page, 'Sicherungen'), set = card(page, 'Orte mit Sicherungen');
  const check = () => card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await check();
  await expect(box.getByRole('row', { name: /^restic\.service/ })).toContainText('aktuell', { timeout: 20_000 }); // found by itself

  // the backup of another server is here: refused with a reason, then saved
  await set.getByRole('button', { name: 'Ort mit Sicherungen hinzufügen' }).click();
  await dialog(page).getByLabel('Verzeichnis oder Datei').fill('srv/backup');
  await dialog(page).getByLabel('Name', { exact: true }).fill('shop-*.sql.gz');
  await dialog(page).getByLabel('Mindestgröße in MiB').fill('5');
  await dialog(page).getByLabel('Hier liegt die Sicherung eines anderen Servers').check();
  await checkA11y(page, 'add a place with backups');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('wähle den Server');
  await dialog(page).getByLabel('Gesicherten Server suchen').fill('gesichert');
  await expect(dialog(page).getByText('1 Server gefunden')).toBeVisible();
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('ganzen Pfad');
  await dialog(page).getByLabel('Verzeichnis oder Datei').fill('/srv/backup');
  await confirm(page);
  const entry = set.getByRole('row', { name: /^\/srv\/backup/ });
  await expect(entry).toContainText('5 MiB');
  await expect(entry.getByRole('link', { name: 'gesichert' })).toBeVisible();
  // its own
  await set.getByRole('button', { name: 'Ort mit Sicherungen hinzufügen' }).click();
  await dialog(page).getByLabel('Verzeichnis oder Datei').fill('/srv/backup');
  await dialog(page).getByLabel('Name', { exact: true }).fill('*.tar');
  await dialog(page).getByLabel('Höchstes Alter in Stunden').fill('48');
  await confirm(page);
  await expect(box.getByRole('row', { name: /^\/srv\/backup/ })).toContainText('noch nicht geprüft');
  await check();
  await expect(box.getByRole('row', { name: /^\/srv\/backup/ })).toContainText('aktuell', { timeout: 20_000 });
  await expect(box.getByRole('row', { name: /^\/srv\/backup/ })).toContainText('web.tar, 9 MiB');

  // they grow old, and the service fails
  await request.post('http://127.0.0.1:8094/backups');
  await check();
  await expect(box.getByRole('row', { name: /^restic\.service/ })).toContainText('fehlgeschlagen', { timeout: 20_000 });
  await expect(card(page, 'Warnungen').getByRole('row', { name: /Sicherungsdienst fehlgeschlagen/ })).toContainText('restic.service ist beim letzten Lauf fehlgeschlagen (exit-code).', { timeout: 20_000 });
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with backups');

  // the list, from there to the server that is backed up
  await menu(page, 'Sicherungen');
  await h1(page, 'Sicherungen');
  await page.getByRole('combobox', { name: 'Zustand', exact: true }).selectOption('bad');
  await expect(page.locator('table.backups tbody tr')).toHaveCount(2);
  const old = page.getByRole('row', { name: /shop-\*\.sql\.gz/ });
  await expect(old).toContainText('zu alt');
  await expect(old).toContainText('liegt auf ssh1');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'backups');
  await page.setViewportSize({ width: 320, height: 640 });
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), 'horizontal scrolling').toBe(false);
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'backups on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Als CSV exportieren' }).click();
  expect((await file).suggestedFilename()).toBe('serverinventar-sicherungen.csv');
  await page.getByText('Darstellung und Spalten').click();
  await page.getByLabel('Gruppieren').selectOption('kind');
  await expect(page.getByRole('button', { name: /^Dienst von systemd \(/ })).toBeVisible();
  await page.getByLabel('Gruppieren').selectOption('');
  await old.getByRole('link', { name: 'gesichert' }).click();
  await h1(page, 'gesichert');
  await expect(box.getByRole('row', { name: /^\/srv\/backup/ })).toContainText('Erlaubt sind höchstens 26 Stunden.');
  await expect(card(page, 'Warnungen').getByRole('row', { name: /Sicherung zu alt/ })).toContainText('/srv/backup (shop-*.sql.gz): Die letzte Sicherung ist vom', { timeout: 20_000 });
  await page.goto('/#/hosts?backup=bad');
  await expect(page.getByRole('combobox', { name: 'Sicherungen', exact: true })).toHaveValue('bad');
  await expect(page.locator('table.hosts tbody tr')).toHaveCount(2);

  // the service is gone, on purpose
  await request.post('http://127.0.0.1:8094/backups');
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  await h1(page, 'ssh1');
  await check();
  await expect(box.getByRole('row', { name: /^restic\.service/ })).toContainText('Dienst weg', { timeout: 20_000 });
  await box.getByRole('button', { name: /^Stimmt so restic\.service/ }).click();
  await checkA11y(page, 'a service that is gone');
  await confirm(page, 'Stimmt so');
  await expect(box.getByRole('row', { name: /^restic\.service/ })).toHaveCount(0);

  // for all servers; what only somebody says needs a note
  await page.goto('/#/backup-places');
  await h1(page, 'Orte für alle Server festlegen');
  await page.getByRole('button', { name: 'Ort mit Sicherungen hinzufügen' }).click();
  await dialog(page).getByLabel('Art', { exact: true }).selectOption('stated');
  await expect(dialog(page).getByLabel('Verzeichnis oder Datei')).toBeHidden();
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('schreib in den Hinweis');
  await dialog(page).getByLabel('Hinweis').fill('Snapshots beim Anbieter');
  await confirm(page);
  const said = page.getByRole('row', { name: /^Snapshots beim Anbieter/ });
  await expect(said).toContainText('nur angegeben');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'places with backups for all servers');
  await said.getByRole('button', { name: /^Bearbeiten/ }).click();
  await dialog(page).getByLabel('Hinweis').fill('Snapshots in der Nacht');
  await confirm(page);
  await page.getByRole('button', { name: /^Eintrag löschen Snapshots in der Nacht/ }).click();
  await confirm(page, 'Eintrag löschen');
  await expect(page.getByText('Hier ist nichts festgelegt.')).toBeVisible();

  // the same at every other place: add, change, take away
  const first = async (kind) => { const d = await (await page.request.get(`/api/v1/${kind}`)).json(), x = (d.hosts || d)[0]; return [`/#/${kind}/${x.id}`, x.name]; };
  for (const [place, title] of [await first('hosts'), await first('lists'), await first('networks')]) {
    await page.goto(place);
    await h1(page, title);
    await page.getByRole('button', { name: 'Ort mit Sicherungen hinzufügen' }).click();
    await dialog(page).getByLabel('Verzeichnis oder Datei').fill('/srv/ort');
    await confirm(page);
    const entry = card(page, 'Orte mit Sicherungen').getByRole('row', { name: /^\/srv\/ort/ });
    await entry.getByRole('button', { name: /^Bearbeiten/ }).click();
    await dialog(page).getByLabel('Höchstes Alter in Stunden').fill('50');
    await confirm(page);
    await expect(entry).toContainText('höchstens 50 Stunden');
    await entry.getByRole('button', { name: /^Eintrag löschen/ }).click();
    await confirm(page, 'Eintrag löschen');
    await expect(entry).toHaveCount(0);
  }

  // switched off again it is gone everywhere
  await page.goto('/#/admin/backups');
  await use.uncheck();
  await page.getByRole('button', { name: 'Speichern' }).click();
  await nothing();

  // the server that is backed up is not needed any more
  await page.goto('/#/hosts?q=gesichert');
  await page.getByRole('link', { name: 'gesichert', exact: true }).click();
  await page.getByRole('button', { name: 'In den Papierkorb' }).click();
  await confirm(page, 'In den Papierkorb');
  await h1(page, 'Server');
});

test('websites and applications: find, comment, forget', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Webseiten');
  await h1(page, 'Webseiten');
  await expect(page.getByText('Noch wurde keine Webseite gefunden.')).toBeVisible();
  await addServer(page, '127.0.0.9', 'ssh3');
  await state(page, '○ Host-Key bestätigen');
  await card(page, 'Prüfung').getByRole('button', { name: 'Bestätigen' }).click();
  await confirm(page, 'Bestätigen');
  await state(page, '✓ Vollständig gelesen');
  await page.reload();
  await expect(card(page, 'Container, Webseiten und Anwendungen').getByRole('link', { name: 'shop.example.com' })).toBeVisible();
  await expect(card(page, 'Container, Webseiten und Anwendungen').getByRole('listitem').filter({ hasText: 'WordPress' }).last()).toContainText('Support beendet');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with websites');

  // the list of websites
  await menu(page, 'Webseiten');
  const row = (name) => page.getByRole('row', { name });
  await expect(row(/^shop\.example\.com/)).toContainText('WordPress 6.8.1');
  await expect(row(/^app\.example\.com/)).toContainText('http://127.0.0.1:3000');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'websites');
  await page.getByRole('combobox', { name: 'Art der Webseite', exact: true }).selectOption('wordpress');
  await expect(row(/^app\.example\.com/)).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Version', exact: true }).selectOption('6.8');
  await expect(row(/^shop\.example\.com/)).toBeVisible();
  await expect(page).toHaveURL(/kind=wordpress&version=6\.8/);
  await page.getByRole('combobox', { name: 'Art der Webseite', exact: true }).selectOption('');
  await page.getByRole('button', { name: 'Server', exact: false }).filter({ hasText: '↕' }).click();
  await expect(page.getByRole('columnheader', { name: /^Server/ })).toHaveAttribute('aria-sort', 'ascending');

  // one website: comment, people, plugins
  await row(/^shop\.example\.com/).getByRole('link', { name: 'shop.example.com' }).click();
  await h1(page, 'shop.example.com');
  const facts = card(page, 'Angaben');
  await expect(facts).toContainText('Support beendet');
  await expect(facts).toContainText('Example');
  const plugins = card(page, 'Plugins und Themes');
  await expect(async () => {
    await page.reload();
    await expect(plugins.getByRole('row', { name: /^Akismet/ })).toContainText('5.5', { timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await expect(plugins.getByRole('row', { name: /^Own shop/ })).toContainText('dort nicht zu finden');
  const akismet = plugins.getByRole('row', { name: /^Akismet/ });
  await akismet.getByText('bekannte Lücken: 2').click();
  await expect(akismet.getByRole('listitem').filter({ hasText: 'CVE-2099-0020' })).toContainText('behoben in 5.4.1');
  await expect(akismet.getByRole('listitem').filter({ hasText: 'CVE-2099-0021' })).toContainText('betrifft alles bis 5.4');
  await facts.getByRole('button', { name: 'Kommentieren zu Art der Webseite' }).click();
  await dialog(page).getByLabel('Kommentar').fill('Umzug im Mai');
  await confirm(page);
  await expect(card(page, 'Angaben')).toContainText('Umzug im Mai');
  await page.request.post('/api/v1/contacts', { data: { kind: 'unit', name: 'Webteam' }, headers: { 'X-Requested-With': 'serverinventory' } });
  await card(page, 'Zuständig').getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: /hinzufügen/ }).click();
  await dialog(page).getByRole('combobox').last().selectOption({ label: 'Webteam' });
  await checkA11y(page, 'people of a website');
  await confirm(page);
  await expect(card(page, 'Zuständig')).toContainText('Webteam');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'website');

  // known flaws: from the list to the server and to all servers with the same one
  await menu(page, 'Webseiten');
  await page.getByRole('combobox', { name: 'Sicherheitslücken in Plugins und Themes', exact: true }).selectOption('any');
  await expect(row(/^shop\.example\.com/)).toContainText('bekannte Lücken: 2');
  await expect(row(/^app\.example\.com/)).toHaveCount(0);
  await menu(page, 'Server');
  await page.getByRole('combobox', { name: 'Sicherheitslücken', exact: true }).selectOption('fixed');
  await page.getByRole('link', { name: 'ssh3', exact: true }).click();
  await h1(page, 'ssh3');
  const flaws = card(page, 'Bekannte Sicherheitslücken');
  await expect(flaws).toContainText('mit Korrektur: 2');
  await flaws.getByText('Lücken ansehen').click();
  await expect(flaws.getByRole('row', { name: /^CVE-2099-0004/ })).toContainText('Server bietet das Update nicht an');
  await expect(flaws.getByRole('row', { name: /^CVE-2099-0001/ })).toContainText('Update steht bereit');
  await expect(flaws.getByRole('row', { name: /^CVE-2099-0002/ })).toContainText('noch keine Korrektur');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'known flaws of a server');
  await page.setViewportSize({ width: 320, height: 640 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkA11y(page, 'known flaws on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });
  await flaws.getByRole('link', { name: 'Betroffene Server CVE-2099-0004' }).click();
  await h1(page, 'Server');
  await expect(page.getByText('Nur Server mit der Sicherheitslücke CVE-2099-0004')).toBeVisible();
  await expect(page.getByRole('link', { name: 'ssh3', exact: true })).toBeVisible();

  // the applications, and which servers have which version
  await menu(page, 'Anwendungen');
  await h1(page, 'Anwendungen');
  await expect(row(/^nginx/).first()).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'applications');
  await card(page, 'Alle Versionen').getByRole('row', { name: /^WordPress/ }).getByRole('link').click();
  await h1(page, 'Server');
  await expect(page.getByRole('link', { name: 'ssh3', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'ssh1', exact: true })).toHaveCount(0);
  await menu(page, 'Anwendungen');
  await page.getByRole('combobox', { name: 'Support', exact: true }).selectOption('ended');
  await page.getByRole('link', { name: 'WordPress', exact: true }).click();
  await h1(page, 'WordPress');
  await card(page, 'Angaben').getByRole('button', { name: 'Kommentieren zu Version' }).click();
  await dialog(page).getByLabel('Kommentar').fill('Update ist geplant');
  await confirm(page);
  await expect(card(page, 'Angaben')).toContainText('Update ist geplant');
  await card(page, 'Zuständig').getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: /hinzufügen/ }).click();
  await dialog(page).getByRole('combobox').last().selectOption({ label: 'Webteam' });
  await confirm(page);
  await expect(card(page, 'Zuständig')).toContainText('Webteam');
  await checkA11y(page, 'application');

  // somebody changes a file, and a website is taken away
  await request.post('http://127.0.0.1:8094/shop');
  await page.getByRole('link', { name: 'ssh3', exact: true }).click();
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(card(page, 'Warnungen').getByRole('row', { name: /WordPress/ }).filter({ hasText: 'Critical' })).toContainText('wp-login.php', { timeout: 30_000 });
  await menu(page, 'Webseiten');
  await expect(row(/^shop\.example\.com/)).toContainText('verändert');
  await page.getByLabel('Nur nicht mehr gefundene').check();
  await page.getByRole('link', { name: 'app.example.com', exact: true }).click();
  await expect(page.getByText('nicht mehr gefunden').first()).toBeVisible();
  await checkA11y(page, 'website that is gone');
  await page.getByRole('button', { name: 'Löschen', exact: true }).click();
  await checkA11y(page, 'forget a website');
  await confirm(page, 'Löschen');
  await h1(page, 'Webseiten');
  await page.getByRole('link', { name: 'shop.example.com', exact: true }).click();
  await expect(card(page, 'Veränderte Kerndateien').getByRole('row', { name: /wp-login\.php/ })).toBeVisible();
  await checkA11y(page, 'website with changed files');

  // the suspicious files: why, since when, who; then somebody has looked at them
  const suspects = card(page, 'Verdächtige Dateien');
  const bad = suspects.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'wp-content/uploads/2026/12/x.php' }) });
  await expect(bad).toContainText('Programm im Ordner für Bilder und Dokumente');
  await bad.getByText('Einzelheiten und Spuren').click();
  await expect(bad.getByRole('row', { name: /Die Datei wurde aufgerufen/ })).toContainText('198.51.100.7');
  await expect(bad.getByRole('row', { name: /Anmeldung über SSH/ })).toContainText('deploy');
  await expect(bad.getByRole('row', { name: /de\.mo/ })).toBeVisible();
  await expect(bad).toContainText('Das Änderungsdatum ist deutlich älter');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'suspicious files');
  await page.setViewportSize({ width: 320, height: 640 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkA11y(page, 'suspicious files on a small screen');
  await page.setViewportSize({ width: 1280, height: 720 });
  await bad.getByRole('button', { name: 'Gehört hierher' }).click();
  await dialog(page).getByLabel('Grund oder Hinweis').fill('selbst geschrieben');
  await checkA11y(page, 'a suspicious file belongs here');
  await confirm(page, 'Gehört hierher');
  await suspects.getByText('Geprüft oder nicht mehr da (1)').click();
  await expect(bad).toContainText('selbst geschrieben');
  await suspects.getByRole('button', { name: 'Ist entfernt' }).click();
  await confirm(page, 'Ist entfernt');
  await expect(suspects).toContainText('Keine offenen verdächtigen Dateien.');

  await menu(page, 'Anwendungen');
  await page.getByLabel('Nur nicht mehr gefundene').check();
  await page.getByRole('link', { name: 'Redis', exact: true }).click();
  await page.getByRole('button', { name: 'Löschen', exact: true }).click();
  await confirm(page, 'Löschen');
  await h1(page, 'Anwendungen');

  // what may be fetched from the internet
  await menu(page, 'Verbindungen');
  const online = card(page, 'Abrufe aus dem Internet');
  await expect(online).toBeVisible();
  await online.getByRole('button').click();
  await checkA11y(page, 'what is fetched');
  await dialog(page).getByRole('checkbox').last().uncheck();
  await confirm(page);
  await expect(page.locator('#live')).toHaveText('Gespeichert.');
});

test('sources: add, confirm the Git server, suggestions, visit of a website', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Quellen');
  await h1(page, 'Quellen');
  await expect(page.getByText('Es gibt noch keine Quellen.')).toBeVisible();
  const add = page.getByRole('button', { name: 'Quelle anlegen' }), row = (name) => page.getByRole('row', { name });

  // a repository over SSH: the app makes a key, and waits until somebody knows the server
  await add.click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Betrieb');
  await expect(dialog(page).getByLabel('Anmeldung').getByRole('option')).toHaveText(['Keine, das Repository ist öffentlich', 'Mit Passwort oder Token']);
  await dialog(page).getByLabel('Adresse').fill('ssh://git@127.0.0.1:8093/betrieb.git');
  await expect(dialog(page).getByLabel('Anmeldung').getByRole('option')).toHaveText(['Mit einem Schlüssel', 'Mit Passwort oder Token']);
  await expect(dialog(page).getByRole('textbox', { name: /^Ordner/ })).toHaveCount(0);
  await checkA11y(page, 'new source');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('heading', { name: 'Schlüssel für Betrieb' })).toBeVisible();
  await expect(dialog(page).locator('code')).toHaveText(/^ssh-ed25519 /);
  await checkA11y(page, 'key of a source');
  await confirm(page, 'Schließen');
  await expect(row(/^Betrieb/)).toContainText('Wartet auf Bestätigung des Git-Servers', { timeout: 30_000 });
  await page.getByRole('button', { name: 'Schlüssel prüfen' }).click();
  await expect(dialog(page).locator('code')).toHaveText(/^SHA256:/);
  await checkA11y(page, 'key of a Git server');
  await confirm(page, 'Bestätigen');
  await expect(row(/^Betrieb/)).toContainText('Anmeldung abgelehnt', { timeout: 30_000 });
  await expect(page.getByRole('button', { name: 'Schlüssel prüfen' })).toHaveCount(0);

  // a folder of the collector
  await add.click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Doku');
  await dialog(page).getByLabel('Art', { exact: true }).selectOption('folder');
  await expect(dialog(page).getByLabel('Adresse')).toBeHidden();
  await dialog(page).getByRole('textbox', { name: /^Ordner/ }).fill('gibt-es-nicht');
  await confirm(page);
  await expect(row(/^Doku/)).toContainText('Diesen Ordner gibt es nicht', { timeout: 30_000 });
  await row(/^Doku/).getByRole('button', { name: 'Bearbeiten' }).click();
  await dialog(page).getByRole('textbox', { name: /^Ordner/ }).fill('doku');
  await dialog(page).getByLabel('Worum es darin geht').selectOption('sites');
  await dialog(page).getByLabel('Webseite suchen').fill('shop.example');
  await expect(dialog(page).getByText('Gefundene Webseiten: 1')).toBeVisible();
  await checkA11y(page, 'source about a website');
  await dialog(page).getByLabel('Worum es darin geht').selectOption('');
  await confirm(page);
  await expect(row(/^Doku/)).toContainText('In Ordnung', { timeout: 30_000 });
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'sources');

  // what was found there
  await row(/^Doku/).getByRole('link', { name: /Vorschläge aus Doku/ }).click();
  await h1(page, 'Vorschläge');
  const total = page.locator('main > .count'), item = (what) => page.locator('.suggestion').filter({ has: page.locator('p.muted').getByText(what, { exact: true }) });
  await expect(total).toHaveText('5 Vorschläge');
  await item('Vorhanden seit').getByRole('button', { name: /^Ändern und übernehmen/ }).click();
  await expect(dialog(page)).toContainText('als Kommentar');
  await expect(dialog(page).getByLabel('Vorhanden seit')).toHaveValue('In Betrieb seit: März 2021');
  await checkA11y(page, 'accept a date');
  await confirm(page, 'Übernehmen');
  await expect(total).toHaveText('4 Vorschläge');
  await item('Zuständig: Fachlich').locator('summary').click();
  await expect(item('Zuständig: Fachlich')).toContainText('doku/web.md');
  await checkA11y(page, 'suggestions');
  await item('Zweck').getByRole('button', { name: /^Übernehmen/ }).click();
  await expect(total).toHaveText('3 Vorschläge');
  await expect(total).toBeFocused();
  await item('Zuständig: Fachlich').getByRole('button', { name: /^Ändern und übernehmen/ }).click();
  await dialog(page).getByLabel('Aufgabe').selectOption('privacy');
  await expect(dialog(page).getByLabel('E-Mail')).toHaveValue('sina@example.com');
  await checkA11y(page, 'accept a suggestion');
  await confirm(page, 'Übernehmen');
  await expect(total).toHaveText('2 Vorschläge');
  await item('Auftragsverarbeiter').getByRole('button', { name: /^Verwerfen/ }).click();
  await expect(total).toHaveText('1 Vorschlag');
  await page.getByLabel('Zustand').selectOption('dismissed');
  await expect(item('Auftragsverarbeiter')).toContainText('Verworfen von Ada Admin');
  await item('Auftragsverarbeiter').getByRole('button', { name: /^Zurückholen/ }).click();
  await expect(page.getByText('Kein Vorschlag passt zu diesem Filter.')).toBeVisible();
  await page.getByLabel('Zustand').selectOption('');
  await expect(total).toHaveText('2 Vorschläge');

  // several at once; what would replace something else stays for a look
  const shop = sql("SELECT id FROM sites WHERE name='shop.example.com' AND container_id IS NULL");
  sql(`UPDATE privacy SET legal='{a}' WHERE site_id=${shop}`);
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.locator('.bulk').getByRole('button', { name: 'Übernehmen' }).click();
  await expect(page.locator('main .notice')).toContainText('Übernommen: 1. Noch offen: 1.');
  await item('Rechtsgrundlage').getByRole('button', { name: /^Übernehmen/ }).click();
  await expect(dialog(page)).toContainText('Es wird ersetzt.');
  await expect(dialog(page)).toContainText('Einwilligung (lit. a)');
  await checkA11y(page, 'replace what is entered');
  await confirm(page, 'Ersetzen');
  await expect(total).toHaveText('0 Vorschläge');

  // the website has it now, and nothing of the password came along
  await page.goto(`/#/sites/${shop}`);
  await expect(card(page, 'Zuständig')).toContainText('Sina Shop');
  await expect(page.locator('p.description').getByText('In Betrieb seit: März 2021')).toBeVisible();
  await expect(card(page, 'Vorschläge')).toContainText('Keine offenen Vorschläge.');
  expect(sql("SELECT count(*) FROM suggestion_places WHERE excerpt LIKE '%Kakadu%'") + sql("SELECT count(*) FROM audit_log a WHERE a::text LIKE '%Kakadu%'")).toBe('00');

  // the visit of a website: asked for, because somebody is responsible already
  const visited = sql(`WITH s AS (INSERT INTO sites (host_id, server, name, ports, running) SELECT id, 'nginx', 'besuch.example.com', '8094', true FROM hosts WHERE name='ssh3' RETURNING id),
    d AS (INSERT INTO duties (contact_id, duty, site_id) SELECT c.id, 'technical', s.id FROM s, contacts c WHERE c.name='Webteam') SELECT id FROM s`);
  await page.goto(`/#/sites/${visited}`);
  const found = card(page, 'Vorschläge');
  await expect(found).toContainText('Noch nicht besucht');
  await found.getByRole('button', { name: 'Jetzt besuchen' }).click();
  await expect(found).toContainText('Verein Beispiel', { timeout: 30_000 });
  await expect(found).toContainText('✓ Besucht');
  await found.locator('summary').click();
  await expect(found.getByRole('link', { name: /besuch\.example\.com:8094\/impressum/ })).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'website with suggestions');
  await page.goto('/#/hosts');
  await page.goto(`/#/hosts/${sql("SELECT id FROM hosts WHERE name='ssh3'")}`);
  await card(page, 'Vorschläge').getByRole('button', { name: /^Verwerfen/ }).first().click();
  await expect(card(page, 'Vorschläge')).toHaveCount(0);

  // visits can be switched off
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Webseiten besuchen').selectOption('no');
  await confirm(page);
  await page.goto(`/#/sites/${visited}`);
  await expect(found).toContainText('Besuche sind ausgeschaltet');
  await expect(found.getByRole('button', { name: 'Jetzt besuchen' })).toHaveCount(0);

  // read again, delete
  await menu(page, 'Quellen');
  await row(/^Doku/).getByRole('button', { name: 'Jetzt lesen' }).click();
  await expect(page.locator('#live')).toHaveText('Die Quelle wird gelesen.');
  await row(/^Betrieb/).getByRole('button', { name: 'Löschen' }).click();
  await checkA11y(page, 'delete a source');
  await confirm(page, 'Löschen');
  await expect(row(/^Betrieb/)).toHaveCount(0);
});

test('sources: the language model reads ordinary sentences', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  // the language model reads what the rules cannot; until it runs, the passage waits
  await page.goto('/#/sources');
  await h1(page, 'Quellen');
  const row = (name) => page.getByRole('row', { name }), model = page.locator('p.model');
  await expect(model).toContainText('Das Sprachmodell antwortet nicht');
  await page.getByRole('button', { name: 'Quelle anlegen' }).click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Notizen');
  await dialog(page).getByLabel('Art', { exact: true }).selectOption('folder');
  await dialog(page).getByRole('textbox', { name: /^Ordner/ }).fill('notiz');
  await confirm(page);
  await expect(row(/^Notizen/)).toContainText('Absätze, die noch auf das Sprachmodell warten: 1', { timeout: 30_000 });
  await checkA11y(page, 'sources without the model');
  await page.request.post('http://127.0.0.1:8094/model');
  await expect.poll(() => sql('SELECT state FROM model_status'), { timeout: 60_000 }).toBe('ok');
  await page.reload();
  await expect(model).toContainText('✓ test-model läuft');
  await expect(row(/^Notizen/).getByRole('link', { name: /Vorschläge aus Notizen/ })).toBeVisible({ timeout: 30_000 });
  await expect(row(/^Notizen/)).not.toContainText('auf das Sprachmodell warten');
  await row(/^Notizen/).getByRole('link', { name: /Vorschläge aus Notizen/ }).click();
  const item = (what) => page.locator('.suggestion').filter({ has: page.locator('p.muted').getByText(what, { exact: true }) });
  await expect(page.locator('main > .count')).toHaveText('1 Vorschlag');
  await expect(item('Zuständig: Technik')).toContainText('Nora Notiz');
  await item('Zuständig: Technik').locator('summary').click();
  await expect(item('Zuständig: Technik')).toContainText('Vom Sprachmodell gefunden, nicht von einer festen Regel.');
  await checkA11y(page, 'suggestion of the model');
});

test('own network: only what is in the list, and where websites lead', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  const id = (name) => sql(`SELECT id FROM hosts WHERE name='${name}'`);
  const small = async (what) => { // the same page on a narrow screen, dark
    await page.setViewportSize({ width: 320, height: 640 });
    await page.emulateMedia({ colorScheme: 'dark' });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), `horizontal scrolling: ${what}`).toBe(false);
    await checkA11y(page, `${what} on a small screen, dark`);
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.emulateMedia({ colorScheme: 'light' });
  };
  sql("UPDATE hosts SET name='hinten' WHERE ip='127.0.0.2' AND deleted_at IS NULL"); // the one the search has found
  const front = sql(`INSERT INTO sites (host_id, server, name, kind, target, ports, running) SELECT id, 'nginx', 'vorne.example.com', 'proxy', 'http://hinten:8094/app/, http://127.0.0.1:3000', '80', true FROM hosts WHERE name='ssh1' RETURNING id`);
  const targets = card(page, 'Wohin die Webseite führt');
  await expect.poll(() => sql(`SELECT count(*) FROM site_targets WHERE site_id=${front} AND state <> 'new'`), { timeout: 30_000 }).toBe('2');
  await page.goto(`/#/sites/${front}`);
  await expect(targets).toContainText('Nicht abgefragt: kein eigenes Netz festgelegt');
  await expect(targets).toContainText('Port 3000 ✓ Am selben Server');
  await expect(targets).toContainText('Abgefragt wird erst, wenn ein Admin');
  await expect(targets.getByRole('link', { name: 'hinten' })).toBeVisible();
  await expect(targets.getByRole('button', { name: 'Ziele jetzt abfragen' })).toHaveCount(0);

  // the list: checked, and what it leaves out is shown before it counts
  await menu(page, 'Verbindungen');
  const own = card(page, 'Eigenes Netz');
  await expect(own).toContainText('Die Liste ist leer.');
  await own.getByRole('button', { name: 'Eigenes Netz ändern' }).click();
  const list = dialog(page).getByLabel('Namen, IP-Adressen und Netze');
  await list.fill('10.0.0');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('je Zeile');
  await list.fill('');
  await dialog(page).getByRole('button', { name: 'Meine Netze einfügen' }).click();
  await expect(list).toHaveValue(/127\.0\.0\.0\/29/);
  await list.fill('127.0.0.1\nintern.example.com');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  const effect = dialog(page).getByRole('group', { name: 'Was außerhalb liegt' });
  await expect(effect).toBeFocused();
  await expect(effect.getByRole('link', { name: 'hinten' })).toBeVisible();
  await expect(effect).toContainText('nur zum Teil im eigenen Netz');
  expect(sql('SELECT own_net FROM settings')).toBe('{}');
  await checkA11y(page, 'own network, what is outside');
  await small('own network, what is outside');
  await confirm(page, 'So speichern');
  await expect(own).toContainText('intern.example.com');
  await own.locator('summary').click();
  await expect(own.getByRole('link', { name: 'hinten' })).toBeVisible();
  await checkA11y(page, 'connections with an own network');

  // the server outside, its network and the website say so
  await page.goto(`/#/hosts/${id('hinten')}`);
  await h1(page, 'hinten');
  await expect.poll(() => sql(`SELECT state FROM host_checks WHERE host_id=${id('hinten')}`), { timeout: 30_000 }).toBe('outside');
  await page.reload();
  await state(page, '○ Außerhalb des eigenen Netzes');
  await expect(card(page, 'Prüfung')).toContainText('Der Sammler verbindet sich nicht mit ihm.');
  const leading = card(page, 'Webseiten, die hierher führen');
  await expect(leading).toContainText('vorne.example.com holt Seiten von hier (Port 8094), auf ssh1');
  await checkA11y(page, 'server outside');
  await page.goto(`/#/networks/${sql("SELECT id FROM networks WHERE name='Suche'")}`);
  await expect(card(page, 'Server in diesem Netz suchen')).toContainText('Nur ein Teil dieses Netzes gehört zum eigenen Netz.');
  await expect.poll(() => sql(`SELECT count(*) FROM site_targets WHERE site_id=${front} AND state='outside' AND next_at > now()`), { timeout: 30_000 }).toBe('1');
  await page.goto(`/#/sites/${front}`);
  await expect(targets).toContainText('Nicht abgefragt: außerhalb des eigenen Netzes');
  // an answer as it is written down; asking itself is tested with the server, because here everything is this machine
  sql(`UPDATE site_targets SET state='ok', status=200, server='Apache', product='WordPress 6.8.1', title='Laden', read_at=now(), tried_at=now() WHERE site_id=${front} AND port=8094`);
  await page.reload();
  await expect(targets).toContainText('✓ Antwortet');
  await expect(targets).toContainText('WordPress 6.8.1');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'website with targets');
  await small('website with targets');
  await targets.getByRole('button', { name: 'Ziele jetzt abfragen' }).click();
  await expect(targets.getByRole('heading', { level: 2 })).toBeFocused();
  await expect(targets).toContainText('Nicht abgefragt: außerhalb des eigenen Netzes', { timeout: 30_000 });

  // without the list everything is checked again
  await menu(page, 'Verbindungen');
  await own.getByRole('button', { name: 'Eigenes Netz ändern' }).click();
  await list.fill('');
  await confirm(page);
  await expect(own).toContainText('Die Liste ist leer.');
  await expect.poll(() => sql(`SELECT state FROM host_checks WHERE host_id=${id('hinten')}`), { timeout: 30_000 }).not.toBe('outside');
  sql(`DELETE FROM sites WHERE id=${front}`);
});

test('connections on a small screen', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await page.setViewportSize({ width: 320, height: 640 });
  await page.emulateMedia({ colorScheme: 'dark' });
  const noOverflow = async (name) => {
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), `horizontal scrolling on ${name}`).toBe(false);
  };
  for (const name of ['Verbindungen', 'Host-Keys', 'Neu gefunden', 'Warnungen', 'Meldungen', 'Webseiten', 'Anwendungen', 'Überwachte Verzeichnisse', 'Vorschläge', 'Quellen']) { await menu(page, name); await noOverflow(name); await checkA11y(page, `${name} on a small screen, dark`); }
  await page.goto('/#/modules');
  await noOverflow('commands');
  await expect(page.getByRole('heading', { level: 3, name: 'Freiwillig: Server hinter Lastverteilern' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Freiwillige sudo-Regeln' })).toContainText('BalancerMember');
  await expect(page.getByRole('region', { name: 'Zusätzliche sudo-Regeln' })).not.toContainText('BalancerMember');
  await checkA11y(page, 'commands on a small screen, dark');
  await page.goto('/#/hosts?q=ssh1');
  await page.getByRole('link', { name: 'ssh1' }).click();
  await noOverflow('ssh1');
  await checkA11y(page, 'server with data on a small screen, dark');
  await page.goto('/#/sites');
  await page.getByRole('link', { name: 'shop.example.com', exact: true }).click();
  await noOverflow('shop.example.com');
  await checkA11y(page, 'website on a small screen, dark');
});

test('containers: state, flaws, newer image, what is inside, forget', async ({ page, request }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Container');
  await h1(page, 'Container');
  const row = (name) => page.getByRole('row', { name });
  await expect(row(/^worker/)).toContainText('▲ startet immer wieder neu');
  await expect(row(/^worker/)).toContainText('Neustarts in 24 Stunden: 12');
  await expect(row(/^worker/)).toContainText('Alpine Linux v3.25');
  await expect(async () => { // the lists come from the internet
    await page.reload();
    await expect(row(/^web/)).toContainText('mit Korrektur: 1', { timeout: 1000 });
    await expect(row(/^web/)).toContainText('neueres verfügbar', { timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await expect(row(/^tool/)).toContainText('nicht verglichen'); // never "none"
  await expect(row(/^tool/)).toContainText('Stand unbekannt');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'containers');
  await page.getByRole('combobox', { name: 'Riskante Einstellungen', exact: true }).selectOption('any');
  await expect(row(/^web/)).toHaveCount(0);
  await expect(row(/^tool/)).toBeVisible();
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.getByRole('combobox', { name: 'Sicherheitslücken', exact: true }).selectOption('fixed');
  await expect(row(/^tool/)).toHaveCount(0);
  await expect(page).toHaveURL(/flaws=fixed/);

  // one container
  await row(/^web/).getByRole('link', { name: 'web', exact: true }).click();
  await h1(page, 'web');
  const list = card(page, 'Bekannte Sicherheitslücken');
  await expect(list.getByRole('row', { name: /^CVE-2099-0001/ })).toContainText('3.5.1-1+deb13u1');
  await expect(list.getByRole('row', { name: /^CVE-2099-0002/ })).toContainText('noch keine Korrektur');
  await expect(card(page, 'Angaben')).toContainText('127.0.0.1:8080 → 8080/tcp');
  await card(page, 'Angaben').getByRole('button', { name: 'Kommentieren zu Image' }).first().click();
  await dialog(page).getByLabel('Kommentar').fill('wird montags erneuert');
  await confirm(page);
  await expect(card(page, 'Angaben')).toContainText('wird montags erneuert');
  await card(page, 'Zuständig').getByRole('button', { name: 'Zuständige ändern' }).click();
  await dialog(page).getByRole('button', { name: /hinzufügen/ }).click();
  await dialog(page).getByRole('combobox').last().selectOption({ label: 'Webteam' });
  await confirm(page);
  await expect(card(page, 'Zuständig')).toContainText('Webteam');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'container');
  await card(page, 'Im Container').getByRole('link', { name: 'nginx' }).click();
  await h1(page, 'nginx');
  await expect(card(page, 'Angaben').getByRole('link', { name: 'web', exact: true })).toBeVisible();
  await card(page, 'Angaben').getByRole('link', { name: 'web', exact: true }).click();
  await card(page, 'Angaben').getByRole('link', { name: 'shop', exact: true }).click();
  await expect(page.getByText('Nur aus dem Compose-Projekt shop.')).toBeVisible();
  await expect(row(/^tool/)).toHaveCount(0);
  await page.getByRole('button', { name: 'Alle zeigen' }).click();
  await expect(row(/^tool/)).toBeVisible();

  // the server says it too, and warns
  await row(/^worker/).getByRole('link', { name: 'ssh3' }).click();
  await expect(card(page, 'Container, Webseiten und Anwendungen').getByRole('listitem').filter({ hasText: 'worker' })).toContainText('startet immer wieder neu');
  await expect(card(page, 'Warnungen')).toContainText('worker: Neustarts in den letzten 24 Stunden: 12.');

  // what goes stays with its comments until somebody deletes it
  await request.post('http://127.0.0.1:8094/docker');
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(async () => {
    await page.goto('/#/containers?gone=true');
    await page.reload();
    await expect(row(/^web/)).toContainText('nicht mehr gefunden seit', { timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await row(/^web/).getByRole('link', { name: 'web', exact: true }).click();
  await expect(card(page, 'Angaben')).toContainText('wird montags erneuert');
  await page.getByRole('button', { name: 'Löschen', exact: true }).first().click();
  await confirm(page, 'Löschen');
  await h1(page, 'Container');
  await expect(row(/^tool/)).toBeVisible();

  // small and dark
  await page.setViewportSize({ width: 320, height: 700 });
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.reload();
  await expect(row(/^tool/)).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkA11y(page, 'containers, small and dark');
  await row(/^tool/).getByRole('link', { name: 'tool', exact: true }).click();
  await h1(page, 'tool');
  await expect(card(page, 'Angaben')).toContainText('privilegiert');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkA11y(page, 'container, small and dark');
});

test('helpers: set up, report, confirm, block', async ({ page, request }) => {
  const csrf = { 'X-Requested-With': 'serverinventory' };
  const helper = (token) => ({ post: async (path, data, want = 200) => {
    const r = await request.post(`/api/v1/helper/${path}`, { data, headers: token ? { ...csrf, Authorization: `Helper ${token}` } : csrf });
    expect(r.status(), path).toBe(want);
    return r.json();
  } });
  /** What a helper does: ask, report, done. */
  const report = async (token, name) => {
    const f = helper(token);
    await expect.poll(async () => (await f.post('next', { hostname: name, system: 'linux/amd64', version: 'e2e', root: true })).check, { timeout: 15_000 }).toBe(true);
    await f.post('report', { module: 'system', values: { os_name: 'Debian GNU/Linux 13', os_id: 'debian', os_version: '13', hostname: name, cpu_count: 4 }, unread: {} });
    await f.post('done', { problem: '' });
  };
  const about = (hostname) => ({ hostname, system: 'linux/amd64', version: 'e2e', root: true });
  const code = async () => (await dialog(page).getByRole('region', { name: 'Code, nach dem das Programm fragt' }).textContent()).trim();

  await loginByCommand(page, 'admin@example.com');
  await addServer(page, '10.99.0.1', 'innen');
  await expect(card(page, 'Helfer')).toContainText('kein Helfer eingerichtet');
  await card(page, 'Helfer').getByRole('button', { name: 'Helfer einrichten' }).click();
  const shell = dialog(page).getByRole('region', { name: 'Auf dem Server ausführen' });
  await expect(shell).toContainText('sha256sum -c');
  await checkA11y(page, 'set up a helper');
  // the command really fetches a program with this checksum
  const text = await shell.textContent();
  const file = await request.get(text.match(/http\S+program\/\S+/)[0]);
  expect(createHash('sha256').update(await file.body()).digest('hex')).toBe(text.match(/[0-9a-f]{64}/)[0]);
  await dialog(page).getByLabel('System').selectOption({ label: 'Windows (x86-64)' });
  await expect(dialog(page).getByRole('region', { name: /PowerShell als Administrator/ })).toContainText('Get-FileHash');
  await page.setViewportSize({ width: 320, height: 640 });
  await checkA11y(page, 'set up a helper, small');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await page.setViewportSize({ width: 1280, height: 720 });
  const { token } = await helper().post('join', { code: await code(), ...about('innen') });
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();
  await expect(card(page, 'Helfer')).toContainText('Meldet sich');
  await report(token, 'innen');
  await page.reload();
  await state(page, '✓ Vollständig gelesen');
  await expect(card(page, 'System')).toContainText('Debian GNU/Linux 13');
  await expect(card(page, 'Verbindung')).toContainText('Über den Helfer am Server');
  await checkA11y(page, 'server with a helper');

  // blocked: refused at once, the data stays
  await card(page, 'Helfer').getByRole('button', { name: 'Helfer sperren' }).click();
  await confirm(page, 'Helfer sperren');
  await expect(card(page, 'Helfer')).toContainText('kein Helfer eingerichtet');
  await helper(token).post('next', about('innen'), 401);
  await expect(card(page, 'System')).toContainText('Debian GNU/Linux 13');

  // many: a code, and each one is confirmed
  await menu(page, 'Helfer');
  await h1(page, 'Helfer');
  await page.getByRole('button', { name: 'Sammelcode erzeugen' }).click();
  await dialog(page).getByRole('button', { name: 'Code erzeugen' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Gib einen Namen an');
  await dialog(page).getByLabel('Bezeichnung des Codes').fill('Rollout');
  await checkA11y(page, 'code for many');
  await dialog(page).getByRole('button', { name: 'Code erzeugen' }).click();
  const many = await code();
  const tokens = [];
  for (const name of ['innen', 'neu1', 'fremd']) tokens.push((await helper().post('join', { code: many, ...about(name) })).token);
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();
  await expect(page.getByRole('row', { name: /^Rollout/ })).toContainText('47');
  await checkA11y(page, 'helpers');
  await page.emulateMedia({ colorScheme: 'dark' });
  await checkA11y(page, 'helpers, dark');
  await page.emulateMedia({ colorScheme: 'light' });

  await menu(page, 'Übersicht');
  await expect(page.locator('.tile').filter({ hasText: 'Helfer zu bestätigen' })).toContainText('3');
  await menu(page, 'Helfer');
  await page.getByRole('button', { name: 'Bestätigen innen' }).click();
  await expect(dialog(page).getByLabel('Server', { exact: false }).last()).toContainText('innen');
  await checkA11y(page, 'confirm a helper');
  await confirm(page, 'Bestätigen');
  await expect(page.getByRole('row', { name: /^innen/ })).toHaveCount(0);
  await report(tokens[0], 'innen');
  await page.getByRole('button', { name: 'Bestätigen neu1' }).click();
  await dialog(page).getByLabel('Zu welchem Server gehört er?').selectOption('new');
  await dialog(page).getByLabel('Adresse').fill('10.99.0.2');
  await confirm(page, 'Bestätigen');
  await report(tokens[1], 'neu1');
  await page.getByRole('button', { name: 'Ablehnen fremd' }).click();
  await confirm(page, 'Ablehnen');
  await expect(page.getByText('Kein Helfer wartet')).toBeVisible();
  await helper(tokens[2]).post('next', about('fremd'), 401);
  await page.getByRole('button', { name: 'Löschen Rollout' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Es gibt keinen gültigen Sammelcode.')).toBeVisible();
  await helper().post('join', { code: many, ...about('spät') }, 401);
  await menu(page, 'Server');
  await page.getByRole('link', { name: 'neu1', exact: true }).click();
  await state(page, '✓ Vollständig gelesen');
});

test('outposts: add, set up, check through, block, delete', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await menu(page, 'Verbindungen');
  await page.getByRole('button', { name: 'Zugang anlegen' }).click();
  await dialog(page).getByLabel('Name', { exact: false }).first().fill('Außen');
  await dialog(page).getByLabel('Benutzer').fill('inventar');
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await dialog(page).getByRole('button', { name: 'Schließen' }).click();

  // without an outpost the settings say where to get one
  await addServer(page, '127.0.0.10', 'außen');
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Weg').selectOption('outpost');
  await dialog(page).getByRole('link', { name: 'Außenstellen' }).click();
  await h1(page, 'Außenstellen');
  await expect(page.getByText('Es gibt noch keine Außenstelle.')).toBeVisible();
  await page.getByRole('button', { name: 'Außenstelle anlegen' }).click();
  await dialog(page).getByRole('button', { name: 'Speichern' }).click();
  await expect(dialog(page).getByRole('alert')).toContainText('Gib der Außenstelle einen Namen');
  await dialog(page).getByLabel('Name der Außenstelle').fill('Werk 1');
  await checkA11y(page, 'add an outpost');
  await confirm(page);
  const row = (name) => page.getByRole('row', { name: new RegExp(`^${name}`) });
  await expect(row('Werk 1')).toContainText('Noch nicht eingerichtet');
  await page.getByRole('button', { name: 'Umbenennen Werk 1' }).click();
  await dialog(page).getByLabel('Name der Außenstelle').fill('Werk Nord');
  await confirm(page);

  // the command follows what is typed
  await page.getByRole('button', { name: 'Einrichten Werk Nord' }).click();
  const shell = dialog(page).getByRole('region', { name: 'Auf dem Server ausführen' });
  await expect(shell).toContainText('--networks 192.0.2.0/24');
  await dialog(page).getByLabel('Erlaubte Netze').fill('127.0.0.10/32, $(rm)');
  await dialog(page).getByLabel('Erlaubte Ports').fill('8093');
  await expect(shell).toContainText(/outpost setup --server \S+ --networks 127\.0\.0\.10\/32 --ports 8093$/);
  await checkA11y(page, 'set up an outpost');
  await page.setViewportSize({ width: 320, height: 640 });
  await checkA11y(page, 'set up an outpost, small');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await page.setViewportSize({ width: 1280, height: 720 });
  const code = (await dialog(page).getByRole('region', { name: 'Code, nach dem das Programm fragt' }).textContent()).trim();
  const program = spawn('/tmp/si-e2e-outpost', [new URL(page.url()).origin, code, '127.0.0.10/32', '8093'], { stdio: 'inherit' });
  const ended = new Promise(done => { program.on('exit', done); });
  try {
    await dialog(page).getByRole('button', { name: 'Schließen' }).click();
    await expect(async () => { await page.reload(); await expect(row('Werk Nord')).toContainText('Verbunden', { timeout: 500 }); }).toPass({ timeout: 15_000 });
    await expect(row('Werk Nord')).toContainText('127.0.0.10/32');
    await checkA11y(page, 'outposts');
    await page.emulateMedia({ colorScheme: 'dark' });
    await checkA11y(page, 'outposts, dark');
    await page.emulateMedia({ colorScheme: 'light' });
    await page.setViewportSize({ width: 320, height: 640 });
    await checkA11y(page, 'outposts, small');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await page.setViewportSize({ width: 1280, height: 720 });

    // a server behind it
    await menu(page, 'Server');
    await page.getByRole('link', { name: 'außen', exact: true }).click();
    await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
    await dialog(page).getByLabel('Weg').selectOption('outpost');
    await dialog(page).getByLabel('Außenstelle', { exact: false }).last().selectOption({ label: 'Werk Nord' });
    await dialog(page).getByLabel('Port').fill('8093');
    await dialog(page).getByLabel('Zugänge hier festlegen').check();
    await dialog(page).getByRole('button', { name: 'Zugang hinzufügen' }).click();
    await dialog(page).getByLabel('Zugang', { exact: true }).selectOption({ label: 'Außen (inventar)' });
    await checkA11y(page, 'connection through an outpost');
    await confirm(page);
    await expect(card(page, 'Verbindung')).toContainText('Über eine Außenstelle: Werk Nord');
    await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
    await card(page, 'Prüfung').getByRole('button', { name: 'Bestätigen' }).click({ timeout: 20_000 });
    await confirm(page, 'Bestätigen');
    await state(page, '✓ Vollständig gelesen');
    await expect(card(page, 'System')).toContainText('web4');

    // it logs in itself: with a login only it can read, and never with that of the collector
    await menu(page, 'Außenstellen');
    await h1(page, 'Außenstellen');
    await expect(row('Werk Nord')).toContainText('Sammler, durch die Außenstelle hindurch');
    await page.getByRole('button', { name: 'Anmeldung ändern Werk Nord' }).click();
    await dialog(page).getByRole('radio', { name: 'Außenstelle selbst, mit eigenen Zugängen' }).check();
    await checkA11y(page, 'who logs in behind an outpost');
    await page.setViewportSize({ width: 320, height: 640 });
    await checkA11y(page, 'who logs in behind an outpost, small');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await page.setViewportSize({ width: 1280, height: 720 });
    await confirm(page);
    await expect(row('Werk Nord')).toContainText('Außenstelle selbst, mit eigenen Zugängen');
    await menu(page, 'Server');
    await page.getByRole('link', { name: 'außen', exact: true }).click();
    await expect(card(page, 'Verbindung')).toContainText('Die Außenstelle meldet sich selbst an.');
    await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
    await expect(card(page, 'Prüfung')).toContainText('hier ist kein Zugang für sie eingetragen', { timeout: 20_000 });
    await menu(page, 'Verbindungen');
    await page.getByRole('button', { name: 'Zugang anlegen' }).click();
    await dialog(page).getByLabel('Name', { exact: false }).first().fill('Nur Nord');
    await dialog(page).getByLabel('Benutzer').fill('inventar');
    await dialog(page).getByLabel('Wer meldet sich damit an').selectOption({ label: 'Außenstelle Werk Nord' });
    await checkA11y(page, 'login for an outpost');
    await dialog(page).getByRole('button', { name: 'Speichern' }).click();
    await dialog(page).getByRole('button', { name: 'Schließen' }).click();
    await expect(page.getByRole('row', { name: /^Nur Nord/ })).toContainText('Außenstelle Werk Nord');
    await menu(page, 'Server');
    await page.getByRole('link', { name: 'außen', exact: true }).click();
    await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
    await dialog(page).getByRole('button', { name: 'Zugang hinzufügen' }).click();
    await dialog(page).getByLabel('Zugang', { exact: true }).last().selectOption({ label: 'Nur Nord (inventar), Außenstelle Werk Nord' });
    await confirm(page);
    await expect(card(page, 'Verbindung')).toContainText('Nur Nord (inventar)');
    await expect(card(page, 'Verbindung')).not.toContainText('Außen (inventar)');
    await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
    await state(page, '✓ Vollständig gelesen');

    // blocked: the program is thrown out, and the server says why it cannot be checked
    await menu(page, 'Außenstellen');
    await expect(page.getByRole('button', { name: 'Löschen Werk Nord' })).toHaveCount(0); // in use
    await page.getByRole('button', { name: 'Sperren Werk Nord' }).click();
    await confirm(page, 'Sperren');
    await expect(row('Werk Nord')).toContainText('Gesperrt');
    expect(await ended).toBe(1);
  } finally { program.kill(); }
  await menu(page, 'Server');
  await page.getByRole('link', { name: 'außen', exact: true }).click();
  await card(page, 'Prüfung').getByRole('button', { name: 'Jetzt prüfen' }).click();
  await state(page, '▲ Außenstelle nicht verfügbar');
  await expect(card(page, 'Prüfung')).toContainText('noch nicht eingerichtet oder wurde gesperrt');
  await checkA11y(page, 'server behind a blocked outpost');
  await card(page, 'Verbindung').getByRole('button', { name: 'Verbindung ändern' }).click();
  await dialog(page).getByLabel('Weg').selectOption('direct');
  await confirm(page);
  await menu(page, 'Außenstellen');
  await h1(page, 'Außenstellen');
  await expect(page.getByRole('button', { name: 'Löschen Werk Nord' })).toHaveCount(0); // a login still belongs to it
  await menu(page, 'Verbindungen');
  await page.getByRole('button', { name: 'Löschen Nur Nord' }).click();
  await confirm(page, 'Löschen');
  await menu(page, 'Außenstellen');
  await page.getByRole('button', { name: 'Löschen Werk Nord' }).click();
  await confirm(page, 'Löschen');
  await expect(page.getByText('Es gibt noch keine Außenstelle.')).toBeVisible();
});
