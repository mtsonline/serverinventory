import { test, expect } from '@playwright/test';
import { loginByCommand, checkA11y, menu, track, writeRequests } from './helpers.js';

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
  const missing = page.getByRole('region', { name: 'Updates im Einzelnen' });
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
  await page.getByRole('combobox', { name: 'Betriebssystem' }).selectOption({ index: 1 });
  await expect(page.locator('table.hosts tbody th')).toHaveText(['ssh1', 'ssh2']);
  await checkA11y(page, 'servers with state');
  await page.getByRole('button', { name: 'Alle auf dieser Seite auswählen' }).click();
  await page.getByRole('button', { name: 'Jetzt prüfen' }).click();
  await expect(page.getByText('0 Server ausgewählt')).toBeVisible();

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
  await page.getByRole('link', { name: 'Suche', exact: true }).click();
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
  await page.getByRole('link', { name: 'ssh1', exact: true }).click();
  const box = card(page, 'Warnungen');
  const row = (name) => box.getByRole('row', { name });
  await expect(row(/Sicherheitsupdates fehlen/)).toContainText('Pakete: 1. Ältestes fehlendes Update seit: heute.');
  await expect(row(/Paketliste veraltet/)).toContainText('Hard');
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'server with warnings');
  await page.screenshot({ path: '/tmp/w1.png' });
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
  await page.getByLabel('Was', { exact: true }).selectOption('list_age');
  await expect(page.getByRole('row', { name: /Paketliste veraltet/ }).first()).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'warnings');
  await page.screenshot({ path: '/tmp/w2.png', fullPage: true });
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
  await page.screenshot({ path: '/tmp/w3.png', fullPage: true });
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
  await page.screenshot({ path: '/tmp/n1.png', fullPage: true });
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
  await page.screenshot({ path: '/tmp/s1.png', fullPage: true });
  await page.getByLabel('Art der Webseite', { exact: true }).selectOption('wordpress');
  await expect(row(/^app\.example\.com/)).toHaveCount(0);
  await page.getByLabel('Version', { exact: true }).selectOption('6.8');
  await expect(row(/^shop\.example\.com/)).toBeVisible();
  await expect(page).toHaveURL(/kind=wordpress&version=6\.8/);
  await page.getByLabel('Art der Webseite', { exact: true }).selectOption('');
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
  await page.screenshot({ path: '/tmp/s2.png', fullPage: true });

  // the applications, and which servers have which version
  await menu(page, 'Anwendungen');
  await h1(page, 'Anwendungen');
  await expect(row(/^nginx/).first()).toBeVisible();
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'applications');
  await page.screenshot({ path: '/tmp/s3.png', fullPage: true });
  await card(page, 'Alle Versionen').getByRole('row', { name: /^WordPress/ }).getByRole('link').click();
  await h1(page, 'Server');
  await expect(page.getByRole('link', { name: 'ssh3', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'ssh1', exact: true })).toHaveCount(0);
  await menu(page, 'Anwendungen');
  await page.getByLabel('Support', { exact: true }).selectOption('ended');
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

test('connections on a small screen', async ({ page }) => {
  await loginByCommand(page, 'admin@example.com');
  await page.setViewportSize({ width: 320, height: 640 });
  await page.emulateMedia({ colorScheme: 'dark' });
  const noOverflow = async (name) => {
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
    expect(await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth), `horizontal scrolling on ${name}`).toBe(false);
  };
  for (const name of ['Verbindungen', 'Host-Keys', 'Neu gefunden', 'Warnungen', 'Meldungen', 'Webseiten', 'Anwendungen']) { await menu(page, name); await noOverflow(name); await checkA11y(page, `${name} on a small screen, dark`); }
  await page.goto('/#/modules');
  await noOverflow('commands');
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
  await page.screenshot({ path: '/tmp/c1.png', fullPage: true });
  await page.getByLabel('Riskante Einstellungen', { exact: true }).selectOption('any');
  await expect(row(/^web/)).toHaveCount(0);
  await expect(row(/^tool/)).toBeVisible();
  await page.getByRole('button', { name: 'Filter zurücksetzen' }).click();
  await page.getByLabel('Sicherheitslücken', { exact: true }).selectOption('fixed');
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
  await page.evaluate(() => scrollTo(0, 0));
  await checkA11y(page, 'container');
  await page.screenshot({ path: '/tmp/c2.png', fullPage: true });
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
  await page.screenshot({ path: '/tmp/c3.png', fullPage: true });
  await row(/^tool/).getByRole('link', { name: 'tool', exact: true }).click();
  await h1(page, 'tool');
  await expect(card(page, 'Angaben')).toContainText('privilegiert');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  await checkA11y(page, 'container, small and dark');
});
