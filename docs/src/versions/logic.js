/**
 * The version switcher of the documentation: which versions there are, what they are called and where the same page is in another.
 *
 * What a page knows when it is built is its own version (config.mjs). The others it learns when it is read, from versions.json in
 * the root of the site, which tools/docsversions writes when it puts the versions together, so a page that was built before a
 * release offers that release. What the switcher shows and where it goes are decided here, as functions of plain values, so that
 * they are tested without a browser (logic.test.mjs); mount.js is the part that touches the page.
 */

/** The version of versions.json that this script reads. */
export const SCHEMA = 1;
/** The id of the development documentation, which is the root of the site. */
export const DEVELOPMENT = 'next';

/**
 * @typedef {{id: string, kind: 'development' | 'release', path: string, release?: string}} Entry
 * @typedef {{latest: string, versions: Entry[]}} Manifest
 */

/**
 * The manifest that the site publishes, or null when what was read is not one that this script understands (another schema, a file
 * that is not what the tool writes): the switcher stays hidden then, which is what a page with no other version does. The paths
 * are only the ones that the tool writes, so that a manifest cannot send a reader anywhere but to a version of this site.
 *
 * @param {unknown} value
 * @returns {Manifest | null}
 */
export function parseManifest(value) {
	if (typeof value !== 'object' || value === null || Array.isArray(value)) return null;
	const manifest = /** @type {Record<string, unknown>} */ (value);
	if (manifest.schema !== SCHEMA || !Array.isArray(manifest.versions)) return null;
	const seen = new Set();
	/** @type {Entry[]} */
	const versions = [];
	for (const raw of manifest.versions) {
		if (typeof raw !== 'object' || raw === null) return null;
		const { id, kind, path, release } = /** @type {Record<string, unknown>} */ (raw);
		if (typeof id !== 'string' || !/^(?:next|v[0-9]+)$/.test(id) || seen.has(id)) return null;
		if (kind !== (id === DEVELOPMENT ? 'development' : 'release')) return null;
		if (path !== (id === DEVELOPMENT ? '/' : `/${id}/`)) return null;
		seen.add(id);
		versions.push({ id, kind, path, ...(typeof release === 'string' && release !== '' ? { release } : {}) });
	}
	const latest = typeof manifest.latest === 'string' ? manifest.latest : '';
	if (latest !== '' && !versions.some((v) => v.id === latest && v.kind === 'release')) return null;
	return { latest, versions };
}

/**
 * Whether there is anything to switch to: a release besides the development documentation. Before the first release there is not,
 * and the switcher is not shown.
 *
 * @param {Manifest | null} manifest
 */
export function shouldShow(manifest) {
	return manifest !== null && manifest.versions.some((v) => v.kind === 'release');
}

/**
 * What a version is called in the list: the development documentation by the word for it, a release by its id, with a note on the
 * newest one.
 *
 * @param {Entry} entry
 * @param {string} latest the id of the newest release, or an empty string
 * @param {{development: string, latest: string}} words the words of the language of the page
 */
export function label(entry, latest, words) {
	if (entry.kind === 'development') return words.development;
	return entry.id === latest ? `${entry.id} (${words.latest})` : entry.id;
}

/**
 * What the switcher lists, in the order of the manifest: the development documentation, then the releases, newest first. The page
 * that is being read is marked even when the manifest does not list it any more (a release that has gone out of it), so that the
 * list never says that the reader is somewhere else.
 *
 * @param {Manifest} manifest
 * @param {string} current the id of the version of the page that is being read
 * @param {{development: string, latest: string}} words
 * @returns {{id: string, label: string, path: string, current: boolean}[]}
 */
export function choices(manifest, current, words) {
	const list = manifest.versions.map((entry) => ({
		id: entry.id,
		label: label(entry, manifest.latest, words),
		path: entry.path,
		current: entry.id === current,
	}));
	if (!list.some((choice) => choice.current)) {
		list.push({ id: current, label: current === DEVELOPMENT ? words.development : current, path: current === DEVELOPMENT ? '/' : `/${current}/`, current: true });
	}
	return list;
}

/**
 * The path of a page inside its own version: the base that the build is served under is taken off (`/v1/es/guides/x/` under `/v1`
 * is `/es/guides/x/`). A path that is not under the base is left as it is.
 *
 * @param {string} pathname
 * @param {string} base `''` or a path with a leading slash and no trailing one
 */
export function relativePath(pathname, base) {
	if (base !== '' && (pathname === base || pathname.startsWith(`${base}/`))) {
		const rest = pathname.slice(base.length);
		return rest === '' ? '/' : rest;
	}
	return pathname;
}

/**
 * Where the page that is being read is in another version: the same path inside it, and the same place in it.
 *
 * @param {{path: string}} entry the version to go to
 * @param {{root: string, relative: string, hash?: string}} where the root of the site, the path inside the version that is left
 */
export function pageUrl(entry, { root, relative, hash = '' }) {
	return `${root}${entry.path.replace(/\/$/, '')}${relative}${hash}`;
}

/**
 * The first page of a version, in the language of the page that is being read: where a reader goes when the page they were on is
 * not in the version they chose.
 *
 * @param {{path: string}} entry
 * @param {{root: string, locale?: string}} where `locale` is the code of the language of the page, empty for the one at the root
 */
export function homeUrl(entry, { root, locale = '' }) {
	return `${root}${entry.path}${locale === '' ? '' : `${locale}/`}`;
}
