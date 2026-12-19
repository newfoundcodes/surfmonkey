/**
 * The whole run: reads the two documents (`public/openapi.json` and `public/reference.json`) and the files at the root of
 * the repository, and writes the pages and the pictures of the site into the folders that `root`, the folder of the docs,
 * names. The script `scripts/generate-api-reference.mjs` runs it on the real folder; the test runs it on a copy.
 */
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { generateAssets } from './assets.mjs';
import { countOperations, generateEndpoints } from './endpoints.mjs';
import { generateProject } from './project.mjs';
import { generateReference } from './reference.mjs';

/** Writes everything, and returns the paths of what each module wrote: `{ endpoints, reference, project, assets }`. */
export async function generate({ root }) {
	const publicDir = path.join(root, 'public');
	const docsDir = path.join(root, 'src', 'content', 'docs');
	const repoRoot = path.resolve(root, '..');

	const spec = JSON.parse(await readFile(path.join(publicDir, 'openapi.json'), 'utf8'));
	const ref = JSON.parse(await readFile(path.join(publicDir, 'reference.json'), 'utf8'));

	return {
		endpoints: await generateEndpoints(spec, { endpointsDir: path.join(docsDir, 'api', 'endpoints'), docsDir }),
		reference: await generateReference(ref, { referenceDir: path.join(docsDir, 'reference'), docsDir }),
		project: await generateProject({ repoRoot, projectDir: path.join(docsDir, 'project') }),
		assets: await generateAssets({ root, publicDir, operations: countOperations(spec) }),
	};
}
