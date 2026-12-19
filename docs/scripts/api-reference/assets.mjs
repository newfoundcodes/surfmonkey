/**
 * The pictures that the site is made with and that no copy of is committed: the PNG icons, made from the icon of Surfmonkey
 * (src/assets/icon.png), and the card that the head of every page names as its picture, drawn from an SVG. They are
 * listed in a .gitignore file next to them.
 */
import { readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';

// The icon of Surfmonkey is one picture, src/assets/icon.png, with the same picture as vector paths in src/assets/logo.svg
// (scripts/icons.mjs says how the two are kept together). The PNGs below are made from the picture, and the card draws the
// vector one beside the name.

/** What is inside the <svg> of logo.svg: the tile and the monkey, in a 1024 by 1024 box. */
export const svgInner = (svg) => svg.replace(/^[\s\S]*?<svg\b[^>]*>/, '').replace(/<\/svg>\s*$/, '');

// `logo` is what is inside the <svg> of logo.svg: the tile and the monkey, in a 1024 by 1024 box.
export const ogSvg = (operations, logo) => `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">
  <defs>
    <radialGradient id="glow" cx="50%" cy="0%" r="80%">
      <stop offset="0%" stop-color="#5E6AD2" stop-opacity="0.55"/>
      <stop offset="60%" stop-color="#5E6AD2" stop-opacity="0"/>
    </radialGradient>
    <pattern id="grid" width="48" height="48" patternUnits="userSpaceOnUse">
      <path d="M48 0H0V48" fill="none" stroke="rgba(255,255,255,0.05)" stroke-width="1"/>
    </pattern>
    <linearGradient id="text" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#ffffff"/>
      <stop offset="100%" stop-color="#c7c9d1"/>
    </linearGradient>
  </defs>
  <rect width="1200" height="630" fill="#08090a"/>
  <rect width="1200" height="630" fill="url(#grid)"/>
  <rect width="1200" height="630" fill="url(#glow)"/>
  <svg x="80" y="84" width="72" height="72" viewBox="0 0 1024 1024">${logo}</svg>
  <text x="172" y="134" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="40" font-weight="650" fill="#f7f8f8" letter-spacing="-1.2">Surfmonkey</text>
  <text x="80" y="300" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="84" font-weight="700" fill="url(#text)" letter-spacing="-3.5">Headless Chromium,</text>
  <text x="80" y="392" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="84" font-weight="700" fill="url(#text)" letter-spacing="-3.5">as an HTTP API.</text>
  <text x="80" y="460" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif" font-size="28" fill="#8a8f98" letter-spacing="-0.4">Screenshots · PDFs · scraping · emulation · sessions · interception · automation</text>
  <g transform="translate(80 520)" font-family="JetBrains Mono, SFMono-Regular, Menlo, monospace" font-size="22">
    <rect width="1040" height="56" rx="12" fill="#101114" stroke="rgba(255,255,255,0.1)"/>
    <text x="22" y="36" fill="#62666d">$</text>
    <text x="48" y="36" fill="#d0d6e0">curl -o shot.png 'localhost:9876/api/v1/screenshot?url=https://example.com&amp;fullPage=true'</text>
  </g>
  <g transform="translate(940 92)" font-family="Inter, -apple-system, Segoe UI, Helvetica, Arial, sans-serif">
    <rect width="180" height="40" rx="20" fill="rgba(94,106,210,0.18)" stroke="rgba(94,106,210,0.5)"/>
    <text x="90" y="26" text-anchor="middle" font-size="17" font-weight="600" fill="#b4b8ff">${operations} endpoints</text>
  </g>
</svg>`;

/** Writes the PNGs into the public folder, and returns their paths relative to the folder of the docs. */
export async function generateAssets({ root, publicDir, operations }) {
	const iconFile = path.join(root, 'src', 'assets', 'icon.png');
	const logoFile = path.join(root, 'src', 'assets', 'logo.svg');
	let sharp;
	try {
		sharp = (await import('sharp')).default;
	} catch {
		console.warn('[generate] sharp is not available, skipping PNG assets');
		return [];
	}
	const logo = svgInner(await readFile(logoFile, 'utf8'));
	// The colour of the tile: the picture is a rounded square of one colour with a monkey in it, so a pixel at the middle of
	// its top edge, just inside, is the tile.
	const { data } = await sharp(iconFile).extract({ left: 512, top: 8, width: 1, height: 1 }).removeAlpha().raw().toBuffer({ resolveWithObject: true });
	const tile = { r: data[0], g: data[1], b: data[2] };
	const square = (size) => sharp(iconFile).resize(size, size, { fit: 'fill', kernel: 'lanczos3' });
	const jobs = [
		// iOS rounds the corners itself and paints what is transparent black, so its icon has the tile to the very edge.
		['apple-touch-icon.png', () => square(180).flatten({ background: tile })],
		['icon-192.png', () => square(192)],
		['icon-512.png', () => square(512)],
		// A launcher cuts a maskable icon to a shape of its own, a circle at the smallest: the tile runs to the edge and the
		// picture stays inside the middle 80 % of it, which the cut does not reach.
		[
			'icon-maskable-512.png',
			async () =>
				sharp({ create: { width: 512, height: 512, channels: 3, background: tile } }).composite([
					{ input: await square(410).png().toBuffer(), gravity: 'centre' },
				]),
		],
		// The card is 1200 by 630, which is the size that the head of every page says it is; an SVG is drawn at 72 dpi as sized.
		['og.png', () => sharp(Buffer.from(ogSvg(operations, logo)), { density: 72 })],
	];
	const written = [];
	for (const [name, make] of jobs) {
		await (await make()).png({ compressionLevel: 9 }).toFile(path.join(publicDir, name));
		written.push(`public/${name}`);
	}
	await writeFile(
		path.join(publicDir, '.gitignore'),
		['# Generated by scripts/generate-api-reference.mjs', ...jobs.map(([n]) => n), ''].join('\n'),
	);
	return written;
}
