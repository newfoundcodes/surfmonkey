import { choices, homeUrl, pageUrl, parseManifest, relativePath, shouldShow } from './logic.js';

/** How long the list of versions, and the question whether a page is in another version, are waited for. */
const TIMEOUT_MS = 4000;

/**
 * Wires the version switchers of the page. What a page has to have is what VersionSwitcher.astro renders: elements with
 * data-sm-versions, hidden, each with a select; they carry the version of the page (data-current), the base path it is served
 * under (data-base), the root of the site (data-root), the language of the page (data-locale), the place of versions.json
 * (data-manifest) and the words of the page (data-development, data-latest).
 *
 * It reads versions.json once. The switchers stay hidden when it cannot be read, is not one this script understands or lists no
 * release, so a site that has no other version, a copy of the site that has none and a failed request all look as a site without a
 * switcher. When a reader chooses a version it goes to the same page there, or to the first page of the version, in the language
 * of the page, when the page is not there.
 *
 * @param {Window} [win]
 */
export function mount(win = window) {
	const doc = win.document;
	const roots = /** @type {HTMLElement[]} */ ([...doc.querySelectorAll('[data-sm-versions]')]);
	if (roots.length === 0 || /** @type {any} */ (win).__smVersions) return;
	/** @type {any} */ (win).__smVersions = true;
	const manifestPath = roots[0].dataset.manifest;
	if (!manifestPath) return;
	load(win, manifestPath).then((manifest) => {
		if (manifest && shouldShow(manifest)) for (const root of roots) fill(win, root, manifest);
	});
}

/**
 * The manifest of the site, or null.
 * @param {Window} win
 * @param {string} path
 */
async function load(win, path) {
	const controller = new win.AbortController();
	const timer = win.setTimeout(() => controller.abort(), TIMEOUT_MS);
	try {
		const response = await win.fetch(path, { credentials: 'same-origin', signal: controller.signal });
		return response.ok ? parseManifest(await response.json()) : null;
	} catch {
		return null;
	} finally {
		win.clearTimeout(timer);
	}
}

/**
 * Whether a page is there: true when the site has it, false when it says it has not, null when that could not be found out.
 * @param {Window} win
 * @param {string} url
 * @returns {Promise<boolean | null>}
 */
async function exists(win, url) {
	const controller = new win.AbortController();
	const timer = win.setTimeout(() => controller.abort(), TIMEOUT_MS);
	try {
		const response = await win.fetch(url, { method: 'HEAD', credentials: 'same-origin', signal: controller.signal });
		if (response.status === 404 || response.status === 410) return false;
		return response.ok ? true : null;
	} catch {
		return null;
	} finally {
		win.clearTimeout(timer);
	}
}

/**
 * @param {Window} win
 * @param {HTMLElement} root
 * @param {NonNullable<ReturnType<typeof parseManifest>>} manifest
 */
function fill(win, root, manifest) {
	const select = root.querySelector('select');
	if (!select) return;
	const { current = 'next', base = '', root: site = '', locale = '', development = 'Development', latest = 'latest' } = root.dataset;
	const list = choices(manifest, current, { development, latest });
	select.replaceChildren(
		...list.map((choice) => {
			const option = win.document.createElement('option');
			option.value = choice.id;
			option.textContent = choice.label;
			option.selected = choice.current;
			return option;
		}),
	);
	root.hidden = false;

	select.addEventListener('change', async () => {
		const choice = list.find((c) => c.id === select.value);
		if (!choice || choice.current) return;
		select.setAttribute('aria-busy', 'true');
		const { pathname, hash } = win.location;
		const target = pageUrl(choice, { root: site, relative: relativePath(pathname, base), hash });
		// A page that is not in the other version (it did not exist yet, or no longer) would be the page that says so;
		// the first page of that version is where the reader wanted to be. When it cannot be found out, the page is tried.
		const found = await exists(win, target);
		win.location.assign(found === false ? homeUrl(choice, { root: site, locale }) : target);
	});

	// A page that comes back from the cache of the browser shows the version that the reader chose, not the one it is.
	win.addEventListener('pageshow', (event) => {
		select.removeAttribute('aria-busy');
		if (/** @type {PageTransitionEvent} */ (event).persisted) select.value = current;
	});
}
