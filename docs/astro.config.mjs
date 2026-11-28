// @ts-check
import { readFileSync } from 'node:fs';
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLlmsTxt from 'starlight-llms-txt';
import { satteri } from '@astrojs/markdown-satteri';
import { mermaidPlugin } from './src/plugins/mermaid.mjs';
import { baseLinksPlugin } from './src/plugins/base-links.mjs';
import { taskListLabelsPlugin } from './src/plugins/task-list-labels.mjs';
import { glossaryLinksPlugin } from './src/plugins/glossary-links.mjs';
import { loadGlossary } from './src/glossary.mjs';
import { seoAssets } from './src/integrations/seo-assets.mjs';
import reference from './public/reference.json' with { type: 'json' };
import { cookbookSidebar } from './scripts/cookbook.mjs';
import { localeCodes, starlightLocales } from './src/i18n.mjs';
import { versionSettings } from './src/versions/config.mjs';

// The site is served from the root of its own domain, surfmonkey.newfoundcodes.com
// (GitHub Pages with a custom domain; docs/public/CNAME names it). SITE_URL and
// SITE_BASE override both for previews and forks: a fork published as a
// project site needs SITE_URL=https://<user>.github.io SITE_BASE=/<repository>.
//
// The root of the site is the development documentation. The documentation of a
// release is another build of the same pages, from the tag of the release, served
// under /v1/, /v2/, … (DOCS_VERSION=v1, which puts the base there); see
// src/versions/config.mjs and tools/docsversions.
const site = process.env.SITE_URL || 'https://surfmonkey.newfoundcodes.com';
const version = versionSettings();
const base = version.base || '/';
const siteUrl = `${site.replace(/\/+$/, '')}${base === '/' ? '' : base}`;
/** The page that defines the terms of the documentation, which the pages link to (src/glossary.mjs). */
const glossaryFile = new URL('./src/content/docs/reference/glossary.md', import.meta.url);
/** @param {string} path */
const withBase = (path) => (base === '/' ? path : `${base}${path}`);

// RFC 9457 error documents name their type as <site>/errors/<code>; those
// URLs resolve to the error code reference so a client can follow them.
// Astro prefixes the base to redirect sources but not to destinations.
const errorRedirects = Object.fromEntries(
	(reference.errorCodes ?? []).map((e) => [`/errors/${e.code}`, withBase(`/reference/error-codes/#${e.code}`)]),
);

/**
 * The words of a sidebar label in every language: the English label, and under
 * `translations` what src/content/i18n/<language>.json says for the key, the
 * same file the components read, so a word is translated in one place.
 * @param {string} key
 * @param {string} english
 */
const labelled = (key, english) => ({
	label: english,
	translations: Object.fromEntries(
		localeCodes().map((code) => [code, JSON.parse(readFileSync(new URL(`./src/content/i18n/${code}.json`, import.meta.url), 'utf8'))[key]]),
	),
});

/** @type {import('@astrojs/starlight/types').StarlightUserConfig['sidebar']} */
const sidebar = [
	{ ...labelled('sm.section.getting-started', 'Getting started'), items: [{ autogenerate: { directory: 'getting-started' } }] },
	{ ...labelled('sm.section.guides', 'Guides'), items: [{ autogenerate: { directory: 'guides' } }] },
	// Generated from examples/*.sh by scripts/generate-cookbook.mjs; the sidebar reads the same headers.
	{ ...labelled('sm.section.cookbook', 'Cookbook'), items: cookbookSidebar() },
	{ ...labelled('sm.section.migrating', 'Migrating'), items: [{ autogenerate: { directory: 'migrating' } }] },
	{ ...labelled('sm.section.concepts', 'Concepts'), items: [{ autogenerate: { directory: 'concepts' } }] },
	{ ...labelled('sm.section.configuration', 'Configuration'), items: [{ autogenerate: { directory: 'configuration' } }] },
	{ ...labelled('sm.section.deployment', 'Deployment'), items: [{ autogenerate: { directory: 'deployment' } }] },
	{ ...labelled('sm.section.operations', 'Operations'), items: [{ autogenerate: { directory: 'operations' } }] },
	{
		...labelled('sm.section.api', 'API'),
		items: [
			{ ...labelled('sm.sidebar.api.overview', 'Overview'), slug: 'api/overview' },
			{ ...labelled('sm.sidebar.api.conventions', 'Conventions'), slug: 'api/conventions' },
			{ ...labelled('sm.sidebar.api.versioning', 'Versioning'), slug: 'api/versioning' },
			{ ...labelled('sm.sidebar.api.authentication', 'Authentication'), slug: 'api/authentication' },
			{ ...labelled('sm.sidebar.api.errors', 'Errors'), slug: 'api/errors' },
			{ ...labelled('sm.sidebar.api.openapi', 'OpenAPI document'), slug: 'api/openapi' },
			{ ...labelled('sm.sidebar.api.clients', 'Client examples'), slug: 'api/clients' },
			{ ...labelled('sm.sidebar.api.collections', 'Postman, Insomnia and Bruno'), slug: 'api/collections' },
			{ ...labelled('sm.sidebar.api.endpoints', 'Endpoints'), items: [{ autogenerate: { directory: 'api/endpoints' } }] },
		],
	},
	{ ...labelled('sm.section.reference', 'Reference'), items: [{ autogenerate: { directory: 'reference' } }] },
	{ ...labelled('sm.section.project', 'Project'), items: [{ autogenerate: { directory: 'project' } }] },
];

export default defineConfig({
	site,
	base,
	trailingSlash: 'ignore',
	compressHTML: true,
	redirects: errorRedirects,
	build: {
		format: 'directory',
		inlineStylesheets: 'auto',
	},
	prefetch: {
		prefetchAll: true,
		defaultStrategy: 'viewport',
	},
	markdown: {
		processor: satteri({
			mdastPlugins: [mermaidPlugin, baseLinksPlugin(base)],
			hastPlugins: [
				taskListLabelsPlugin,
				// The first use of a term of the glossary on a page links to its entry. The glossary is English, so the pages that
				// are translated (src/content/docs/<code>/) are left to their translators.
				glossaryLinksPlugin({
					entries: loadGlossary(glossaryFile),
					base,
					file: glossaryFile,
					skip: (file) => localeCodes().some((code) => file.replaceAll('\\', '/').includes(`/src/content/docs/${code}/`)),
				}),
			],
		}),
	},
	vite: {
		build: {
			// Mermaid's layout engines (elk, cytoscape) are large, lazily loaded
			// chunks; raising the limit keeps the build log free of the size warning.
			chunkSizeWarningLimit: 1600,
		},
	},
	integrations: [
		starlight({
			title: 'Surfmonkey',
			// English at the root of the domain, every translation under its code (src/i18n.mjs).
			defaultLocale: 'root',
			locales: starlightLocales(),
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
				{ icon: 'seti:json', label: 'OpenAPI document', href: `${siteUrl}/openapi.json` },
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
				'@fontsource-variable/geist-mono',
				'./src/styles/theme.css',
				'./src/styles/print.css',
			],
			expressiveCode: {
				// One dark theme in both colour schemes: docs.polar.sh renders dark
				// code blocks on its light pages, and the frame colours below are
				// Linear's panel tokens (#0f1011 / #141516 / #23252a / #d0d6e0).
				themes: ['poimandres'],
				useStarlightDarkModeSwitch: false,
				useStarlightUiThemeColors: false,
				styleOverrides: {
					borderRadius: '8px',
					borderWidth: '1px',
					borderColor: '#23252a',
					codeBackground: '#0f1011',
					codeFontFamily: 'var(--sm-font-mono)',
					codeFontSize: '0.8125rem',
					codeLineHeight: '1.65',
					codePaddingBlock: '0.875rem',
					codePaddingInline: '1rem',
					uiFontFamily: 'var(--sm-font-sans)',
					uiFontSize: '0.75rem',
					uiLineHeight: '1.4',
					focusBorder: '#5e6ad2',
					scrollbarThumbColor: 'rgba(255, 255, 255, 0.1)',
					scrollbarThumbHoverColor: 'rgba(255, 255, 255, 0.2)',
					frames: {
						shadowColor: 'transparent',
						frameBoxShadowCssValue: 'none',
						editorActiveTabIndicatorTopColor: 'transparent',
						editorActiveTabIndicatorBottomColor: '#f7f8f8',
						editorActiveTabIndicatorHeight: '1px',
						editorActiveTabForeground: '#f7f8f8',
						editorActiveTabBackground: '#0f1011',
						editorActiveTabBorderColor: '#23252a',
						editorTabBarBackground: '#141516',
						editorTabBarBorderColor: '#23252a',
						editorTabBarBorderBottomColor: '#23252a',
						editorTabsMarginInlineStart: '0',
						editorTabsMarginBlockStart: '0',
						editorTabBorderRadius: '0',
						editorBackground: '#0f1011',
						terminalTitlebarBackground: '#141516',
						terminalTitlebarBorderBottomColor: '#23252a',
						terminalTitlebarForeground: '#8a8f98',
						terminalTitlebarDotsForeground: 'transparent',
						terminalTitlebarDotsOpacity: '0',
						terminalBackground: '#0f1011',
						inlineButtonBackground: '#0f1011',
						inlineButtonBackgroundIdleOpacity: '0',
						inlineButtonBackgroundHoverOrFocusOpacity: '1',
						inlineButtonBackgroundActiveOpacity: '1',
						inlineButtonBorder: '#34343a',
						inlineButtonBorderOpacity: '1',
						inlineButtonForeground: '#8a8f98',
						tooltipSuccessBackground: '#191a1b',
						tooltipSuccessForeground: '#f7f8f8',
					},
					textMarkers: {
						markBackground: 'rgba(94, 106, 210, 0.16)',
						markBorderColor: 'rgba(94, 106, 210, 0.6)',
						insBackground: 'rgba(39, 166, 68, 0.14)',
						insBorderColor: 'rgba(39, 166, 68, 0.6)',
						delBackground: 'rgba(235, 87, 87, 0.14)',
						delBorderColor: 'rgba(235, 87, 87, 0.6)',
					},
				},
			},
			components: {
				ThemeProvider: './src/components/ThemeProvider.astro',
				Header: './src/components/Header.astro',
				Sidebar: './src/components/Sidebar.astro',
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
				// The documentation of a release is a copy of the pages of the development documentation as they were: it is read, and not found.
				{ tag: 'meta', attrs: { name: 'robots', content: version.noindex ? 'noindex, follow' : 'index, follow, max-image-preview:large, max-snippet:-1, max-video-preview:-1' } },
				{ tag: 'meta', attrs: { name: 'application-name', content: 'Surfmonkey Docs' } },
				{ tag: 'meta', attrs: { name: 'apple-mobile-web-app-title', content: 'Surfmonkey' } },
				// The image of a page for social cards is in the head that src/routeData.ts makes: the card of the page, or /og.png.
				{ tag: 'meta', attrs: { name: 'twitter:site', content: '@nthnn_' } },
				{ tag: 'link', attrs: { rel: 'icon', type: 'image/svg+xml', href: withBase('/favicon.svg') } },
				{ tag: 'link', attrs: { rel: 'apple-touch-icon', sizes: '180x180', href: withBase('/apple-touch-icon.png') } },
				{ tag: 'link', attrs: { rel: 'manifest', href: withBase('/site.webmanifest') } },
				{ tag: 'link', attrs: { rel: 'sitemap', type: 'application/xml', href: withBase('/sitemap.xml') } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'application/atom+xml', title: 'Surfmonkey releases', href: withBase('/feed.xml') } },
				{ tag: 'link', attrs: { rel: 'service-desc', type: 'application/openapi+json;version=3.1', href: withBase('/openapi.json') } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms.txt', href: withBase('/llms.txt') } },
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', title: 'llms-full.txt', href: withBase('/llms-full.txt') } },
				{ tag: 'link', attrs: { rel: 'author', href: withBase('/humans.txt') } },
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
						'- Configuration is layered: defaults, YAML/JSON file, SURFMONKEY_<SECTION>_<KEY> environment variables, --section.key flags. The file has a JSON Schema at /config.schema.json for editors (`# yaml-language-server: $schema=…`).',
						'- Release binaries embed the browser; browser.source (auto|bundled|system), browser.path and browser.bundleDir control which browser runs and where the embedded one is unpacked. `surfmonkey browser info` and GET /api/v1/system/info (browserRuntime) report it.',
						'- Every page of this documentation is also available as Markdown by appending .md to its path (for example /guides/screenshots.md), and the machine readable OpenAPI document is at /openapi.json.',
					].join('\n'),
					optionalLinks: [
						{ label: 'OpenAPI 3.1 document (JSON)', url: `${siteUrl}/openapi.json`, description: 'Machine readable description of every endpoint, schema and error.' },
						{ label: 'OpenAPI 3.1 document (YAML)', url: `${siteUrl}/openapi.yaml` },
						{ label: 'Reference catalogue (JSON)', url: `${siteUrl}/reference.json`, description: 'Devices, network presets, automation steps, error codes, configuration fields and metrics as JSON.' },
						{ label: 'Configuration JSON Schema', url: `${siteUrl}/config.schema.json`, description: 'JSON Schema (draft-07) of the configuration file for editor validation and completion: every setting with type, default, allowed values and description.' },
						{ label: 'Source code', url: 'https://github.com/newfoundcodes/surfmonkey' },
						{ label: 'Releases and installers', url: 'https://github.com/newfoundcodes/surfmonkey/releases' },
					],
					customSets: [
						{ label: 'Getting started', description: 'Installation, first requests and core ideas.', paths: ['getting-started/**'] },
						{ label: 'Guides', description: 'Task oriented guides for every feature.', paths: ['guides/**'] },
						{ label: 'Cookbook', description: 'Twenty runnable shell recipes for the most common tasks: screenshots, PDFs, scraping, logins, visual regression, recordings and monitoring.', paths: ['cookbook/**'] },
						{ label: 'Migrating', description: 'What maps to what when moving from Browserless, Gotenberg, urlbox, ScreenshotOne or a Playwright or Puppeteer server to Surfmonkey, with request translations.', paths: ['migrating/**'] },
						{ label: 'Concepts and architecture', description: 'How the server, the embedded browser, the browser pool, sessions, pages and interception work.', paths: ['concepts/**'] },
						{ label: 'Configuration', description: 'Every configuration option and how to set it.', paths: ['configuration/**', 'reference/configuration'] },
						{ label: 'Deployment', description: 'systemd, apt and dnf repositories and other package managers, Docker, Kubernetes and its Helm chart, Windows, macOS and reverse proxies.', paths: ['deployment/**', 'operations/**'] },
						{ label: 'API reference', description: 'Every endpoint with parameters, schemas and examples.', paths: ['api/**'] },
						{ label: 'Reference catalogues', description: 'Devices, presets, steps, error codes, metrics and headers.', paths: ['reference/**'] },
					],
					promote: ['index*', 'getting-started/**'],
					demote: ['project/**'],
					// The files for agents are in English; the translations are still mirrored as Markdown at /es/<page>.md.
					exclude: ['404', ...localeCodes().map((code) => `${code}/**`), ...localeCodes()],
				}),
			],
		}),
		seoAssets({ site: siteUrl }),
	],
});
