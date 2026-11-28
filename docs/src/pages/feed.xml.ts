import type { APIRoute } from 'astro';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { SITE_URL as SITE } from '../site';
import { UNRELEASED, anchorOf, embeddedBrowser, parseChangelog } from '../changelog.mjs';

export const prerender = true;

const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/**
 * Atom feed of releases, built from CHANGELOG.md so subscribers learn about
 * new versions without polling GitHub. Each entry that has an "Embedded
 * browser:" line carries it as a category with the scheme
 * `<site>/embedded-browser`, which "surfmonkey upgrade --check" reads.
 */
export const GET: APIRoute = async () => {
	let releases: ReturnType<typeof parseChangelog>['sections'] = [];
	try {
		const { sections } = parseChangelog(await readFile(path.resolve(process.cwd(), '..', 'CHANGELOG.md'), 'utf8'));
		releases = sections.filter((section) => section.version.toLowerCase() !== UNRELEASED.toLowerCase());
	} catch {
		releases = [];
	}
	const updated = releases[0]?.date ? `${releases[0].date}T00:00:00Z` : new Date().toISOString();
	const entries = releases
		.map((r) => {
			const url = `${SITE}/project/changelog/#${anchorOf(r)}`;
			const browser = embeddedBrowser(r.body);
			return [
				'  <entry>',
				`    <title>Surfmonkey ${escape(r.version)}</title>`,
				`    <id>${escape(`${SITE}/releases/${r.version}`)}</id>`,
				`    <link href="${escape(url)}"/>`,
				`    <updated>${r.date ? `${r.date}T00:00:00Z` : updated}</updated>`,
				browser ? `    <category scheme="${escape(`${SITE}/embedded-browser`)}" term="${escape(browser)}"/>` : '',
				`    <content type="text">${escape(r.body)}</content>`,
				'  </entry>',
			]
				.filter((line) => line !== '')
				.join('\n');
		})
		.join('\n');
	const xml = [
		'<?xml version="1.0" encoding="utf-8"?>',
		'<feed xmlns="http://www.w3.org/2005/Atom">',
		'  <title>Surfmonkey releases</title>',
		'  <subtitle>Release notes for Surfmonkey, headless Chromium as an HTTP API</subtitle>',
		`  <link href="${SITE}/feed.xml" rel="self"/>`,
		`  <link href="${SITE}/project/changelog/"/>`,
		`  <id>${SITE}/feed.xml</id>`,
		`  <updated>${updated}</updated>`,
		'  <author><name>Nathanne Isip</name></author>',
		entries,
		'</feed>',
		'',
	].join('\n');
	return new Response(xml, { headers: { 'Content-Type': 'application/atom+xml; charset=utf-8' } });
};
