// Neue Version setzen: node tools/release.mjs [patch|minor|major|X.Y.Z]   (ohne Angabe: patch)
// Die Versionsnummer (SemVer) steht in VERSION. Das Skript erhöht sie, schreibt sie in index.html,
// js/state.js und sw.js, nennt dort die Module, die gleich beim Start gebraucht werden, und hängt sie als ?v=… an die eigenen Dateiadressen, damit kein Zwischenspeicher
// alte und neue Dateien mischt. In sw.js steht danach auch die Liste aller Dateien für den Offline-Betrieb.
// Der Server bekommt die Nummer beim Docker-Build.
//   patch: Fehlerbehebung und kleine Änderungen   minor: neue Funktionen   major: Inkompatibles
// node tools/release.mjs --check prüft nur, ob alle Stellen dieselbe Nummer tragen und die Dateiliste stimmt (Exit-Code 1 sonst).
import { readFileSync, writeFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

const root = new URL('../', import.meta.url).pathname;
const pub = join(root, 'web/public');
const semver = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;
const num = String.raw`\d+\.\d+\.\d+`;
// every file the app needs offline
const scripts = readdirSync(join(pub, 'js'), { recursive: true }).filter(f => f.endsWith('.js')).map(f => 'js/' + f.replaceAll('\\', '/')).sort();
const shell = ['./', 'index.html', 'app.css', 'manifest.webmanifest', ...scripts, ...['i18n', 'icons'].flatMap(d => readdirSync(join(pub, d)).sort().map(f => `${d}/${f}`))];
const shellRe = /const SHELL = \[[^\]]*\];/;
const shellText = `const SHELL = [\n${shell.map(f => `  '${f}',\n`).join('')}];`;
// import … from './x.js' and import './x.js', with or without a version
const importRe = String.raw`((?:from|import)\s+['"]\.{1,2}\/[\w./-]+\.js)`;
const current = readFileSync(join(root, 'VERSION'), 'utf8').trim();
// the modules app.js needs at once: index.html names them, so the browser loads them side by side
// instead of finding them one after the other (import() of rarely used pages is left out)
const atStart = [];
(function walk(f) {
  for (const m of readFileSync(join(pub, f), 'utf8').matchAll(/^(?:import|export)\s[^;]*?['"](\.{1,2}\/[^'"?]+)/gm)) {
    const g = join(f, '..', m[1]);
    if (!atStart.includes(g)) { atStart.push(g); walk(g); }
  }
})('js/app.js');
const preloadRe = /(?: *<link rel="modulepreload"[^>]*>\n)*( *<script type="module")/;
const preloadText = (v) => atStart.filter(f => f !== 'js/app.js').sort().map(f => `  <link rel="modulepreload" href="${f}?v=${v}">\n`).join('');
if (!semver.test(current)) throw new Error(`VERSION is not X.Y.Z: ${current}`);

if (process.argv[2] === '--check') {
  const found = [
    ['index.html', new RegExp(`<meta name="app-version" content="(${num})">`)],
    ['js/state.js', new RegExp(`APP_VERSION = '(${num})'`)],
    ['sw.js', new RegExp(`const VERSION = 'serverinventory-v(${num})'`)],
  ].map(([f, re]) => [f, (re.exec(readFileSync(join(pub, f), 'utf8')) || [])[1]]);
  const wrong = found.filter(([, v]) => v !== current);
  for (const [f, v] of wrong) console.error(`${f}: ${v ?? 'no version'} instead of ${current} (run node tools/release.mjs ${current})`);
  let bad = wrong.length;
  for (const f of scripts) {
    const text = readFileSync(join(pub, f), 'utf8');
    for (const m of text.matchAll(new RegExp(`${importRe}([^'"]*)['"]`, 'g'))) if (m[2] !== `?v=${current}`) { bad++; console.error(`${f}: ${m[0]} without ?v=${current}`); }
  }
  if (!readFileSync(join(pub, 'sw.js'), 'utf8').includes(shellText)) { bad++; console.error(`sw.js: the list of files is not up to date (run node tools/release.mjs ${current})`); }
  const page = readFileSync(join(pub, 'index.html'), 'utf8');
  if (page.replace(preloadRe, `${preloadText(current)}$1`) !== page) { bad++; console.error(`index.html: the modules to load first are not up to date (run node tools/release.mjs ${current})`); }
  process.exit(bad ? 1 : 0);
}

const arg = process.argv[2] || 'patch';
let v;
if (semver.test(arg)) v = arg;
else {
  let [ma, mi, pa] = current.split('.').map(Number);
  if (arg === 'major') { ma++; mi = 0; pa = 0; } else if (arg === 'minor') { mi++; pa = 0; } else if (arg === 'patch') pa++;
  else throw new Error('Usage: node tools/release.mjs [patch|minor|major|X.Y.Z|--check]');
  v = `${ma}.${mi}.${pa}`;
}

function edit(file, fn) {
  const p = join(root, file);
  const before = readFileSync(p, 'utf8');
  const after = fn(before);
  if (after !== before) { writeFileSync(p, after); console.log('✓', file); }
}

edit('VERSION', () => v + '\n');
edit('web/public/index.html', s => s.replace(new RegExp(`\\?v=${num}`, 'g'), `?v=${v}`)
  .replace(new RegExp(`<meta name="app-version" content="${num}">`), `<meta name="app-version" content="${v}">`)
  .replace(preloadRe, `${preloadText(v)}$1`));
for (const f of scripts) {
  edit('web/public/' + f, s => s.replace(new RegExp(`${importRe}(\\?v=${num})?(['"])`, 'g'), `$1?v=${v}$3`)
    .replace(new RegExp(`APP_VERSION = '${num}'`), `APP_VERSION = '${v}'`));
}
edit('web/public/sw.js', s => s.replace(new RegExp(`const VERSION = 'serverinventory-v${num}'`), `const VERSION = 'serverinventory-v${v}'`).replace(shellRe, shellText));
console.log(`Version ${v} gesetzt.`);
