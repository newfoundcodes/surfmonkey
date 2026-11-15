import { mkdir, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

/**
 * Writes crawler and discovery files that depend on the final site URL:
 * robots.txt, .well-known/security.txt and humans.txt. They are produced at
 * build time so previews and forks get correct absolute URLs.
 *
 * `site` is the absolute URL of the site root including any base path
 * (`https://newfoundcodes.github.io/surfmonkey`); the files use it for every
 * absolute link and allow crawling of that path.
 *
 * @param {{ site: string }} options
 * @returns {import('astro').AstroIntegration}
 */
export function seoAssets({ site }) {
	const origin = site.replace(/\/+$/, '');
	const sitePath = `${new URL(`${origin}/`).pathname}`;
	return {
		name: 'surfmonkey-seo-assets',
		hooks: {
			'astro:build:done': async ({ dir, logger }) => {
				const out = fileURLToPath(dir);
				const now = new Date();
				const expires = new Date(now.getTime() + 365 * 24 * 60 * 60 * 1000);

				const robots = [
					'# Surfmonkey documentation — https://github.com/newfoundcodes/surfmonkey',
					'# Everything is public. AI crawlers are welcome; a condensed version of the whole site',
					`# is available at ${origin}/llms.txt and ${origin}/llms-full.txt.`,
					'',
					'User-agent: *',
					`Allow: ${sitePath}`,
					'',
					'# Explicitly allow common AI and search crawlers',
					...['GPTBot', 'ChatGPT-User', 'OAI-SearchBot', 'ClaudeBot', 'anthropic-ai', 'Claude-Web', 'PerplexityBot', 'Google-Extended', 'Applebot-Extended', 'Bytespider', 'CCBot', 'cohere-ai', 'Amazonbot', 'DuckAssistBot', 'meta-externalagent', 'Googlebot', 'Bingbot'].flatMap(
						(ua) => [`User-agent: ${ua}`, `Allow: ${sitePath}`, ''],
					),
					`Sitemap: ${origin}/sitemap.xml`,
					`Sitemap: ${origin}/sitemap-index.xml`,
					'',
				].join('\n');

				const security = [
					`Contact: mailto:nathanne@nthnn.dev`,
					`Contact: https://github.com/newfoundcodes/surfmonkey/security/advisories/new`,
					`Expires: ${expires.toISOString()}`,
					`Preferred-Languages: en`,
					`Canonical: ${origin}/.well-known/security.txt`,
					`Policy: https://github.com/newfoundcodes/surfmonkey/blob/main/SECURITY.md`,
					'',
				].join('\n');

				const humans = [
					'/* TEAM */',
					'Author: Nathanne Isip',
					'Contact: nathanne@nthnn.dev',
					'GitHub: https://github.com/nthnn',
					'',
					'/* SITE */',
					`Last update: ${now.toISOString().slice(0, 10)}`,
					'Language: English',
					'Doctype: HTML5',
					'Standards: OpenAPI 3.1, RFC 9457, llms.txt, schema.org',
					'Components: Astro, Starlight, Mermaid, Pagefind, Expressive Code',
					'Fonts: Inter, JetBrains Mono',
					'',
				].join('\n');

				await mkdir(path.join(out, '.well-known'), { recursive: true });
				await Promise.all([
					writeFile(path.join(out, 'robots.txt'), robots),
					writeFile(path.join(out, '.well-known', 'security.txt'), security),
					writeFile(path.join(out, 'humans.txt'), humans),
				]);
				logger.info('wrote robots.txt, humans.txt and .well-known/security.txt');
			},
		},
	};
}
