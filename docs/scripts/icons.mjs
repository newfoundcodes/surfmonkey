/**
 * The icon of Surfmonkey in the sizes that the repository keeps as files.
 *
 * The icon is one picture, `docs/src/assets/icon.png`: a white monkey on a cyan tile, 1024 by 1024 pixels, the corners
 * of the tile transparent. Everything else is made from it:
 *
 *   docs/src/assets/logo.svg, docs/public/favicon.svg    the same picture as vector paths (scripts/trace-icon.py)
 *   docs/public/*.png                                    made at every build by api-reference/assets.mjs
 *   tools/picker/extension/icons/{16,32,48,128}.png      the icons of the browser extension (this script)
 *   internal/api/docs_icon.png                           the favicon of the API reference page (this script)
 *   assets/newfoundcodes-surfmonkey.png                  the picture itself, byte for byte: the logo of README.md (this script)
 *
 * A change of the picture is a change of the first line, then `node scripts/icons.mjs` and a new trace; `npm test`
 * (icons.test.mjs) says when a copy is not the picture any more.
 *
 * usage:
 *   node scripts/icons.mjs            write the icons of the extension, the one of the server and the logo of the README
 *   node scripts/icons.mjs --check    write nothing, and exit 1 when a file is not what would be written
 */

import { copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import sharp from 'sharp';

const docs = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const repo = path.resolve(docs, '..');

/** The picture that every other copy of the icon is made from. */
export const ICON = path.join(docs, 'src', 'assets', 'icon.png');

/** Where the browser extension keeps its icons, and the sizes that its manifest names. */
export const EXTENSION_ICONS = path.join(repo, 'tools', 'picker', 'extension', 'icons');
export const EXTENSION_SIZES = [16, 32, 48, 128];

/** The icon that the server puts in the head of its API reference page, and how big it is. */
export const SERVER_ICON = path.join(repo, 'internal', 'api', 'docs_icon.png');
export const SERVER_ICON_SIZE = 64;

/** The logo that README.md shows: the picture itself, byte for byte, in the folder of the assets of the repository. */
export const README_LOGO = path.join(repo, 'assets', 'newfoundcodes-surfmonkey.png');

/** The files that this script writes, as `[file, size]`. */
export function targets() {
  return [
    ...EXTENSION_SIZES.map((size) => [path.join(EXTENSION_ICONS, `${size}.png`), size]),
    [SERVER_ICON, SERVER_ICON_SIZE],
  ];
}

/** The icon `size` pixels square as a PNG. What was transparent stays transparent. */
export function iconPng(size) {
  return sharp(ICON).resize(size, size, { fit: 'fill', kernel: 'lanczos3' }).png({ compressionLevel: 9 }).toBuffer();
}

/**
 * How far apart two PNGs are: the mean difference per channel, on a scale of 0 to 255, once both are laid on the same
 * background (what is hidden under a transparent pixel is not part of the picture). Different sizes are infinitely far.
 */
export async function distance(a, b) {
  const flat = async (png) => {
    const { data, info } = await sharp(png).flatten({ background: '#ff00ff' }).removeAlpha().raw().toBuffer({ resolveWithObject: true });
    return { data, width: info.width, height: info.height };
  };
  const [left, right] = await Promise.all([flat(a), flat(b)]);
  if (left.width !== right.width || left.height !== right.height) return Infinity;
  let sum = 0;
  for (let i = 0; i < left.data.length; i++) sum += Math.abs(left.data[i] - right.data[i]);
  return sum / left.data.length;
}

/** A copy of an icon is the icon when it is no further from it than rounding and the encoder can make it. */
export const TOLERANCE = 2;

/** The files that are not what would be written, as `[file, why]`. */
export async function stale() {
  const problems = [];
  for (const [file, size] of targets()) {
    if (!existsSync(file)) {
      problems.push([file, 'is missing']);
      continue;
    }
    const off = await distance(readFileSync(file), await iconPng(size));
    if (off > TOLERANCE) problems.push([file, off === Infinity ? `is not ${size} pixels square` : `is ${off.toFixed(1)} away from the icon at ${size} pixels`]);
  }
  // The logo of the README is not a resized copy: it is the file, and a byte that differs is a different picture.
  if (!existsSync(README_LOGO)) problems.push([README_LOGO, 'is missing']);
  else if (!readFileSync(README_LOGO).equals(readFileSync(ICON))) problems.push([README_LOGO, 'is not the icon, byte for byte']);
  return problems;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const check = process.argv.includes('--check');
  if (check) {
    const problems = await stale();
    for (const [file, why] of problems) console.error(`${path.relative(repo, file)} ${why}`);
    if (problems.length) {
      console.error('run `node scripts/icons.mjs` in docs/ to write them again');
      process.exit(1);
    }
    console.log(`[icons] ${targets().length + 1} files are the icon`);
  } else {
    for (const [file, size] of targets()) {
      mkdirSync(path.dirname(file), { recursive: true });
      writeFileSync(file, await iconPng(size));
      console.log(`[icons] ${path.relative(repo, file)} (${size}x${size})`);
    }
    mkdirSync(path.dirname(README_LOGO), { recursive: true });
    copyFileSync(ICON, README_LOGO);
    console.log(`[icons] ${path.relative(repo, README_LOGO)} (the icon itself)`);
  }
}
