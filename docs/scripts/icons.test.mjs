/**
 * The icon of Surfmonkey is one picture and every other copy of it is made from that picture. This holds the copies to
 * it: the vector ones to the PNG, the PNGs of the extension and of the server to the sizes that they are named for, and
 * the names that the site gives as icons to the files that the build writes.
 */

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import sharp from 'sharp';
import { EXTENSION_ICONS, EXTENSION_SIZES, ICON, README_LOGO, SERVER_ICON, SERVER_ICON_SIZE, TOLERANCE, distance, iconPng, stale, targets } from './icons.mjs';

const docs = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const repo = path.resolve(docs, '..');
const read = (...parts) => readFileSync(path.join(docs, ...parts), 'utf8');

const LOGO = path.join(docs, 'src', 'assets', 'logo.svg');
const FAVICON = path.join(docs, 'public', 'favicon.svg');

/** The pixels of an image as RGBA, with its size. */
async function pixels(input) {
  const { data, info } = await sharp(input).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, width: info.width, height: info.height, at: (x, y) => Array.from(data.subarray((y * info.width + x) * 4, (y * info.width + x) * 4 + 4)) };
}

test('the picture is a white monkey on a rounded cyan tile, 1024 pixels square, with transparent corners', async () => {
  const meta = await sharp(ICON).metadata();
  assert.equal(meta.format, 'png');
  assert.deepEqual([meta.width, meta.height], [1024, 1024]);
  assert.equal(meta.hasAlpha, true);
  const icon = await pixels(ICON);
  for (const [x, y] of [[0, 0], [1023, 0], [0, 1023], [1023, 1023]]) assert.equal(icon.at(x, y)[3], 0, `the corner at ${x},${y} is transparent`);
  // The tile, at the middle of the left edge where nothing else is: one colour, all the way to the edge.
  assert.deepEqual(icon.at(0, 512), [0, 197, 255, 255]);
  assert.deepEqual(icon.at(40, 40), [0, 197, 255, 255]);
  // The monkey is white, and there is a good deal of it.
  let white = 0;
  for (let i = 0; i < icon.data.length; i += 4) if (icon.data[i] > 250 && icon.data[i + 1] > 250 && icon.data[i + 2] > 250 && icon.data[i + 3] === 255) white++;
  assert.ok(white > 200_000 && white < 300_000, `${white} white pixels`);
});

test('logo.svg and favicon.svg are the same file, sized for a logo and drawn in the box of the picture', () => {
  const logo = readFileSync(LOGO, 'utf8');
  assert.equal(readFileSync(FAVICON, 'utf8'), logo, 'src/assets/logo.svg and public/favicon.svg differ');
  // Astro reads the size of an imported SVG from these, and the header gives the logo that size before it loads.
  assert.match(logo, /^<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg" width="32" height="32" viewBox="0 0 1024 1024">/);
  assert.match(logo, /<rect width="1024" height="1024" rx="\d+" fill="#00C5FF"\/>/);
  assert.equal((logo.match(/<path /g) ?? []).length, 1, 'the monkey is one path');
  assert.doesNotMatch(logo, /<(image|script|style|text|foreignObject)\b/, 'a vector logo that holds a picture, a script or a font is not one');
  assert.ok(logo.length < 16_384, `${logo.length} bytes is a lot for a logo that is shown on every page`);
});

test('the vector picture is the PNG: drawn at 256 pixels they are a hair apart', async () => {
  const svg = readFileSync(LOGO);
  // 32 pixels at 576 dpi are 256.
  const drawn = await sharp(svg, { density: 576 }).resize(256, 256).png().toBuffer();
  const reference = await iconPng(256);
  const mean = await distance(drawn, reference);
  assert.ok(mean < 1, `the mean difference is ${mean.toFixed(2)} of 255`);
  const [a, b] = await Promise.all([sharp(drawn).flatten({ background: '#ff00ff' }).removeAlpha().raw().toBuffer(), sharp(reference).flatten({ background: '#ff00ff' }).removeAlpha().raw().toBuffer()]);
  let off = 0;
  for (let i = 0; i < a.length; i += 3) if (Math.max(Math.abs(a[i] - b[i]), Math.abs(a[i + 1] - b[i + 1]), Math.abs(a[i + 2] - b[i + 2])) > 96) off++;
  const share = off / (a.length / 3);
  assert.ok(share < 0.01, `${(share * 100).toFixed(2)} % of the pixels are drawn differently`);
});

test('the PNGs of the extension and of the server are the picture at the size that they are named for', async () => {
  assert.deepEqual(targets().map(([, size]) => size), [...EXTENSION_SIZES, SERVER_ICON_SIZE]);
  for (const [file, size] of targets()) {
    const meta = await sharp(file).metadata();
    assert.equal(meta.format, 'png', file);
    assert.deepEqual([meta.width, meta.height], [size, size], file);
    assert.equal(meta.hasAlpha, true, `${file} keeps the transparent corners`);
    const off = await distance(readFileSync(file), await iconPng(size));
    assert.ok(off <= TOLERANCE, `${path.relative(repo, file)} is ${off.toFixed(2)} away from the picture at ${size} pixels`);
  }
  assert.deepEqual(await stale(), []);
});

test('the manifest of the extension names the sizes that there are icons for', () => {
  const manifest = JSON.parse(readFileSync(path.join(EXTENSION_ICONS, '..', 'manifest.json'), 'utf8'));
  const sizes = EXTENSION_SIZES.map(String);
  assert.deepEqual(Object.keys(manifest.icons).sort(), [...sizes].sort());
  assert.deepEqual(Object.keys(manifest.action.default_icon).sort(), [...sizes].sort());
  for (const size of sizes) assert.equal(manifest.icons[size], `icons/${size}.png`);
});

test('the server embeds its icon, and the file is the one that this script writes', () => {
  const source = readFileSync(path.join(repo, 'internal', 'api', 'docs_ui.go'), 'utf8');
  assert.match(source, new RegExp(`//go:embed ${path.basename(SERVER_ICON).replace('.', '\\.')}\\n`));
});

test('the logo that README.md shows is the picture itself, byte for byte', () => {
  assert.ok(readFileSync(README_LOGO).equals(readFileSync(ICON)), 'assets/newfoundcodes-surfmonkey.png is not src/assets/icon.png: run `node scripts/icons.mjs` in docs/');
  const src = path.posix.join('assets', path.basename(README_LOGO));
  const readme = readFileSync(path.join(repo, 'README.md'), 'utf8');
  assert.ok(readme.includes(`<img src="${src}"`), `README.md does not show ${src}`);
});

test('the cards draw the monkey of the logo', () => {
  const logo = readFileSync(LOGO, 'utf8');
  const card = read('scripts', 'og-card.html');
  const tile = logo.match(/<rect [^>]*\/>/)[0];
  const monkey = logo.match(/<path [^>]*\/>/)[0];
  assert.ok(card.includes(tile), 'the tile of the card is not the tile of the logo');
  assert.ok(card.includes(monkey), 'the monkey of the card is not the monkey of the logo');
  assert.ok(card.includes('viewBox="0 0 1024 1024"'), 'the card draws the logo in the box that the logo is drawn in');
});

test('every PNG that the site names as an icon is one that the build writes, and none of them is committed', () => {
  const generator = read('scripts', 'api-reference', 'assets.mjs');
  const ignored = read('public', '.gitignore').split('\n');
  const manifest = JSON.parse(read('public', 'site.webmanifest'));
  const config = read('astro.config.mjs');
  const named = new Set(manifest.icons.map((icon) => icon.src).filter((src) => src.endsWith('.png')).map((src) => path.posix.basename(src)));
  for (const m of config.matchAll(/withBase\('\/([\w-]+\.png)'\)/g)) named.add(m[1]);
  assert.ok(named.size >= 4, `only ${[...named]} are named`);
  for (const name of named) {
    assert.ok(generator.includes(`'${name}'`), `${name} is named as an icon and api-reference/assets.mjs does not write it`);
    assert.ok(ignored.includes(name), `${name} is written by the build and is not in public/.gitignore`);
  }
  // What a launcher cuts to a shape is the one that has the tile to its edge; the others are the picture as it is.
  const purposes = Object.fromEntries(manifest.icons.map((icon) => [path.posix.basename(icon.src), icon.purpose ?? 'any']));
  assert.equal(purposes['icon-maskable-512.png'], 'maskable');
  assert.equal(purposes['icon-512.png'], 'any');
  assert.equal(purposes['icon-192.png'], 'any');
});
