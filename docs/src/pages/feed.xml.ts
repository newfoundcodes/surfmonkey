import type { APIRoute } from 'astro';
import { readFile } from 'node:fs/promises';
import path from 'node:path';

export const prerender = true;

const SITE = 'https://newfoundcodes.github.io/surfmonkey';

const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

interface Release {
	version: string;
	date: string;
	body: string;
}

/** Parses "## [1.2.3] - 2026-01-01" sections of the repository changelog. */
function parseChangelog(text: string): Release[] {
	const releases: Release[] = [];
	const re = /^## \[([^\]]+)\](?: - (\d{4}-\d{2}-\d{2}))?\s*$/gm;
	const matches = [...text.matchAll(re)];
	matches.forEach((m, i) => {
		const start = (m.index ?? 0) + m[0].length;
		const end = i + 1 < matches.length ? matches[i + 1]!.index! : text.indexOf('\n[', start) === -1 ? text.length : text.indexOf('\n[', start);
		releases.push({ version: m[1]!, date: m[2] ?? '', body: text.slice(start, end).trim() });
	});
	return releases.filter((r) => r.version.toLowerCase() !== 'unreleased');
}

/**
 * Atom feed of releases, built from CHANGELOG.md so subscribers learn about
 * new versions without polling GitHub.
 */
export const GET: APIRoute = async () => {
	let releases: Release[] = [];
	try {
		releases = parseChangelog(await readFile(path.resolve(process.cwd(), '..', 'CHANGELOG.md'), 'utf8'));
	} catch {
		releases = [];
	}
	const updated = releases[0]?.date ? `${releases[0].date}T00:00:00Z` : new Date().toISOString();
	const entries = releases
		.map((r) => {
			const url = `${SITE}/project/changelog/#${r.version.replace(/\./g, '')}-${r.date}`;
			return [
				'  <entry>',
				`    <title>Surfmonkey ${escape(r.version)}</title>`,
				`    <id>${escape(`${SITE}/releases/${r.version}`)}</id>`,
				`    <link href="${escape(url)}"/>`,
				`    <updated>${r.date ? `${r.date}T00:00:00Z` : updated}</updated>`,
				`    <content type="text">${escape(r.body)}</content>`,
				'  </entry>',
			].join('\n');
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
