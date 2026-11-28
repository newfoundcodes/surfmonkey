/**
 * Which version of the documentation a build is, from the environment of the build.
 *
 *   DOCS_VERSION   v1, v2, …  the documentation of a release, built from the tag of that release and served under /v1/, /v2/, …
 *                  empty      the development documentation (main), which is the root of the site
 *   DOCS_VERSIONS  1          turns the version switcher on for the development documentation, which the workflow that publishes
 *                  the site does; a release has it on by itself. A build without either has no switcher, so a preview or a fork
 *                  does not look for a versions.json that is not there.
 *   SITE_BASE      where the build is served. A release is served under its own id, so the base ends with it (/v1, or
 *                  /surfmonkey/v1 on a project site); when DOCS_VERSION is set and SITE_BASE is not, it is /<id>.
 *
 * tools/docsversions decides which releases have a version and puts the builds together; this is the part that a build knows.
 * The pages read versions.json, in the root of the site, at run time, so a page that was built before a release offers it.
 */

const ID = /^v[0-9]+$/;

/**
 * The base path as the site uses it: empty for the root of a domain, otherwise a path with a leading slash and no trailing one.
 * @param {string | undefined} value
 */
export function normalizeBase(value) {
	const trimmed = (value ?? '').trim().replace(/\/+$/, '');
	if (trimmed === '') return '';
	return trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
}

/**
 * @param {{env?: Record<string, string | undefined>}} [input]
 * @returns {{id: string, release: boolean, base: string, root: string, enabled: boolean, noindex: boolean, manifestPath: string}}
 *   id            the id of this version: v1, or next for the development documentation
 *   release       whether this is the documentation of a release
 *   base          where this build is served: '' or a path such as /v1
 *   root          where the whole site is served, which versions.json is in: '' or a path such as /surfmonkey
 *   enabled       whether the pages have the version switcher
 *   noindex       whether search engines are told not to index the pages (the documentation of a release is a copy)
 *   manifestPath  where the pages read the list of versions from: on the site that serves them, never on another
 */
export function versionSettings({ env = process.env } = {}) {
	const id = (env.DOCS_VERSION ?? '').trim();
	if (id !== '' && !ID.test(id)) {
		throw new Error(`DOCS_VERSION is "${id}"; the documentation of a release is v<major>, such as v1 (leave it empty for the development documentation)`);
	}
	const given = (env.SITE_BASE ?? '').trim();
	let base = normalizeBase(given);
	if (id !== '' && given === '') base = `/${id}`;
	if (id !== '' && !base.endsWith(`/${id}`)) {
		throw new Error(`SITE_BASE is "${given}"; the documentation of ${id} is served under /${id}, so the base has to end with it`);
	}
	const root = id === '' ? base : base.slice(0, base.length - id.length - 1);
	const flag = (env.DOCS_VERSIONS ?? '').trim().toLowerCase();
	const on = flag !== '' && !['0', 'false', 'no', 'off'].includes(flag);
	return {
		id: id || 'next',
		release: id !== '',
		base,
		root,
		enabled: id !== '' || on,
		noindex: id !== '',
		manifestPath: `${root}/versions.json`,
	};
}
