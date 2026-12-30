// PNG-Symbole aus den SVG-Vorlagen erzeugen: node tools/icons.mjs   (danach node tools/release.mjs)
//   web/public/icons/icon.svg  App-Symbol   tools/badge.svg  einfarbig für die Statusleiste von Android
import { chromium } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const root = new URL('../', import.meta.url).pathname;
const out = join(root, 'web/public/icons');
const icon = readFileSync(join(out, 'icon.svg'), 'utf8');
const badge = readFileSync(join(root, 'tools/badge.svg'), 'utf8');
// iPhones and Android cut the corners themselves: there the background fills the whole square
const square = icon.replace(' rx="112"', '');
if (square === icon) throw new Error('icon.svg: background with rx="112" not found');
const ground = /<rect width="512" height="512" fill="(#[0-9a-f]{6})"/.exec(square)[1];

const files = [
  { name: 'icon-180.png', svg: square, size: 180, ground },
  { name: 'icon-192.png', svg: icon, size: 192 },
  { name: 'icon-512.png', svg: icon, size: 512 },
  // Android may cut to a circle of 80 %: everything that matters stays inside it
  { name: 'icon-maskable-512.png', svg: square, size: 512, ground, scale: 0.84 },
  { name: 'badge-96.png', svg: badge, size: 96 },
];

const browser = await chromium.launch();
try {
  for (const { name, svg, size, ground: bg = 'transparent', scale = 1 } of files) {
    const page = await browser.newPage({ viewport: { width: size, height: size } });
    await page.setContent(`<style>body{margin:0;background:${bg}}svg{display:block;width:${size}px;height:${size}px;transform:scale(${scale})}</style>${svg}`);
    await page.screenshot({ path: join(out, name), omitBackground: bg === 'transparent' });
    await page.close();
    console.log('✓', name);
  }
} finally {
  await browser.close();
}
