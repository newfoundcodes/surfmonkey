// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLlmsTxt from 'starlight-llms-txt';
import { satteri } from '@astrojs/markdown-satteri';
import { mermaidPlugin } from './src/plugins/mermaid.mjs';
import { seoAssets } from './src/integrations/seo-assets.mjs';

const site = process.env.SITE_URL || 'https://newfoundcodes.github.io/surfmonkey';
const base = process.env.SITE_BASE || '/';

/** @type {import('@astrojs/starlight/types').StarlightUserConfig['sidebar']} */
const sidebar = [
	{ label: 'Getting started', items: [{ autogenerate: { directory: 'getting-started' } }] },
	{ label: 'Guides', items: [{ autogenerate: { directory: 'guides' } }] },
	{ label: 'Concepts', items: [{ autogenerate: { directory: 'concepts' } }] },
	{ label: 'Configuration', items: [{ autogenerate: { directory: 'configuration' } }] },
	{ label: 'Deployment', items: [{ autogenerate: { directory: 'deployment' } }] },
	{ label: 'Operations', items: [{ autogenerate: { directory: 'operations' } }] },
	{
		label: 'API',
		items: [
			{ label: 'Overview', slug: 'api/overview' },
			{ label: 'Conventions', slug: 'api/conventions' },
			{ label: 'Authentication', slug: 'api/authentication' },
			{ label: 'Errors', slug: 'api/errors' },
			{ label: 'OpenAPI document', slug: 'api/openapi' },
			{ label: 'Client examples', slug: 'api/clients' },
			{ label: 'Endpoints', items: [{ autogenerate: { directory: 'api/endpoints' } }] },
		],
	},
	{ label: 'Reference', items: [{ autogenerate: { directory: 'reference' } }] },
	{ label: 'Project', items: [{ autogenerate: { directory: 'project' } }] },
];

export default defineConfig({
	site,
	base,
	trailingSlash: 'ignore',
	compressHTML: true,
	build: {
		format: 'directory',
		inlineStylesheets: 'auto',
	},
	prefetch: {
		prefetchAll: true,
		defaultStrategy: 'viewport',
	},
	markdown: {
		processor: satteri({ mdastPlugins: [mermaidPlugin] }),
	},
	integrations: [
		starlight({
			title: 'Surfmonkey',
			description:
				'Surfmonkey turns headless Chromium into a production-ready HTTP API with the browser embedded in the binary: screenshots, PDFs, scraping, device emulation, stateful browser sessions, network interception and scripted automation through 200+ documented endpoints.',
			logo: {
				src: './src/assets/logo.svg',
				alt: 'Surfmonkey',
				replacesTitle: false,
			},
			favicon: '/favicon.svg',
			social: [
				{ icon: 'github', label: 'GitHub', href: 'https://github.com/newfoundcodes/surfmonkey' },
				{ icon: 'seti:json', label: 'OpenAPI document', href: `${site}/openapi.json` },
			],
			editLink: {
				baseUrl: 'https://github.com/newfoundcodes/surfmonkey/edit/main/docs/',
			},
			lastUpdated: true,
			pagination: true,
			credits: false,
			tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
			customCss: [
				'@fontsource-variable/inter',
				'@fontsource-variable/jetbrains-mono',
				'./src/styles/theme.css',
			],
			expressiveCode: {
				themes: ['poimandres', 'github-light-default'],
				useStarlightDarkModeSwitch: true,
				useStarlightUiThemeColors: true,
				styleOverrides: {
					borderRadius: '10px',
					borderWidth: '1px',
					borderColor: 'var(--sm-border)',
					codeFontFamily: 'var(--sm-font-mono)',
					codeFontSize: '0.8125rem',
					codeLineHeight: '1.65',
					uiFontFamily: 'var(--sm-font-sans)',
					frames: {
						shadowColor: 'transparent',
						editorActiveTabIndicatorTopColor: 'var(--sm-accent)',
						editorTabBarBackground: 'var(--sm-bg-elevated)',
						editorActiveTabBackground: 'var(--sm-bg-code)',
						terminalTitlebarBackground: 'var(--sm-bg-elevated)',
						terminalBackground: 'var(--sm-bg-code)',
						editorBackground: 'var(--sm-bg-code)',
						tooltipSuccessBackground: 'var(--sm-accent)',
					},
				},
			},
			components: {
				ThemeProvider: './src/components/ThemeProvider.astro',
				Hero: './src/components/Hero.astro',
				PageTitle: './src/components/PageTitle.astro',
				Footer: './src/components/Footer.astro',
				SiteTitle: './src/components/SiteTitle.astro',
				MarkdownContent: './src/components/MarkdownContent.astro',
			},
			routeMiddleware: './src/routeData.ts',
			head: [
				{ tag: 'meta', attrs: { name: 'theme-color', content: '#08090a', media: '(prefers-color-scheme: dark)' } },
				{ tag: 'meta', attrs: { name: 'theme-color', content: '#ffffff', media: '(prefers-color-scheme: light)' } },
				{ tag: 'meta', attrs: { name: 'color-scheme', content: 'dark light' } },
				{ tag: 'meta', attrs: { name: 'author', content: 'Nathanne Isip' } },
				{ tag: 'meta', attrs: { name: 'robots', content: 'index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1' } },
				{ tag: 'meta', attrs: { name: 'application-name', content: 'Surfmonkey Docs' } },
				{ tag: 'meta', attrs: { name: 'apple-mobile-web-app-title', content: 'Surfmonkey' } },
				{ tag: 'meta', attrs: { property: 'og:image', content: `${site}/og.png` } },
				{ tag: 'meta', attrs: { property: 'og:image:width', content: '1200' } },
				{ tag: 'meta', attrs: { property: 'og:image:height', content: '630' } },
				{ tag: 'meta', attrs: { property: 'og:image:alt', content: 'Surfmonkey — headless Chromium as an HTTP API' } },
				{ tag: 'meta', attrs: { name: 'twitter:image', content: `${site}/og.png` } },
				{ tag: 'meta', attrs: { name: 'twitter:site', content: '@nthnn_' } },
				{ tag: 'link', attrs: { rel: 'icon', type: 'image/svg+xml', href: '/favicon.svg' } },
				{ tag: 'link', attrs: { rel: 'apple-touch-icon', sizes: '180x180', href: '/apple-touch-icon.png' } },
				{ tag: 'link', attrs: { rel: 'manifest', href: '/site.webmanifest' } },
				{ tag: 'link', attrs: { rel: 'sitemap', type: 'application/xml', href: '/sitemap.xml' } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'application/atom+xml', title: 'Surfmonkey releases', href: '/feed.xml' } },
				{ tag: 'link', attrs: { rel: 'service-desc', type: 'application/openapi+json;version=3.1', href: '/openapi.json' } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms.txt', href: '/llms.txt' } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms-full.txt', href: '/llms-full.txt' } },
				{ tag: 'link', attrs: { rel: 'author', href: '/humans.txt' } },
				{ tag: 'link', attrs: { rel: 'license', href: 'https://github.com/newfoundcodes/surfmonkey/blob/main/LICENSE' } },
			],
			sidebar,
			plugins: [
				starlightLlmsTxt({
					projectName: 'Surfmonkey',
					description:
						'Surfmonkey is a Go server that drives headless Chromium through a comprehensive REST API (200+ endpoints): screenshots, PDFs, HTML/text/metadata extraction, declarative scraping, device and network emulation, stateful browser sessions with pages, input, waits, cookies, storage, network interception, Server-Sent Events, an automation step language, batches and asynchronous jobs. It ships as a single self-contained binary that embeds its own Chromium build (Chrome for Testing chrome-headless-shell, unpacked on first start, so no browser installation is required), with Linux, Windows and macOS installers and a Docker image, and is described by an OpenAPI 3.1 document served at /openapi.json.',
					details: [
						'Key facts for working with Surfmonkey:',
						'',
						'- The server listens on http://127.0.0.1:9876 by default; every endpoint lives under /api/v1 except /health, /readyz, /livez, /version, /metrics, /openapi.json, /openapi.yaml and /docs.',
						'- Requests and responses are JSON; binary endpoints (screenshot, pdf, mhtml, record) return raw bytes unless encoding=base64 or encoding=json is set.',
						'- Errors are RFC 9457 application/problem+json documents with a stable machine readable `code` field.',
						'- Durations in request bodies are milliseconds. GET variants accept the same fields as query parameters with dots for nested objects (viewport.width=800).',
						'- Authentication uses the X-API-Key header (or Authorization: Bearer) when security.apiKeys is configured; admin endpoints need an admin key.',
						'- Configuration is layered: defaults, YAML/JSON file, SURFMONKEY_<SECTION>_<KEY> environment variables, --section.key flags.',
						'- Release binaries embed the browser; browser.source (auto|bundled|system), browser.path and browser.bundleDir control which browser runs and where the embedded one is unpacked. `surfmonkey browser info` and GET /api/v1/system/info (browserRuntime) report it.',
						'- Every page of this documentation is also available as Markdown by appending .md to its path (for example /guides/screenshots.md), and the machine readable OpenAPI document is at /openapi.json.',
					].join('\n'),
					optionalLinks: [
						{ label: 'OpenAPI 3.1 document (JSON)', url: `${site}/openapi.json`, description: 'Machine readable description of every endpoint, schema and error.' },
						{ label: 'OpenAPI 3.1 document (YAML)', url: `${site}/openapi.yaml` },
						{ label: 'Reference catalogue (JSON)', url: `${site}/reference.json`, description: 'Devices, network presets, automation steps, error codes, configuration fields and metrics as JSON.' },
						{ label: 'Source code', url: 'https://github.com/newfoundcodes/surfmonkey' },
						{ label: 'Releases and installers', url: 'https://github.com/newfoundcodes/surfmonkey/releases' },
					],
					customSets: [
						{ label: 'Getting started', description: 'Installation, first requests and core ideas.', paths: ['getting-started/**'] },
						{ label: 'Guides', description: 'Task oriented guides for every feature.', paths: ['guides/**'] },
						{ label: 'Concepts and architecture', description: 'How the server, the embedded browser, the browser pool, sessions, pages and interception work.', paths: ['concepts/**'] },
						{ label: 'Configuration', description: 'Every configuration option and how to set it.', paths: ['configuration/**', 'reference/configuration'] },
						{ label: 'Deployment', description: 'systemd, Docker, Kubernetes, Windows, macOS and reverse proxies.', paths: ['deployment/**', 'operations/**'] },
						{ label: 'API reference', description: 'Every endpoint with parameters, schemas and examples.', paths: ['api/**'] },
						{ label: 'Reference catalogues', description: 'Devices, presets, steps, error codes, metrics and headers.', paths: ['reference/**'] },
					],
					promote: ['index*', 'getting-started/**'],
					demote: ['project/**'],
				}),
			],
		}),
		seoAssets({ site }),
	],
});
