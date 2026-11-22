#!/usr/bin/env node
/**
 * Writes public/playground.json, the data of the playground on the endpoint
 * pages (see playground-data.mjs), from public/openapi.json and
 * public/reference.json. The file is generated and git-ignored; the panel loads
 * it the first time somebody opens one. Run with `npm run generate`.
 */
import { readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { buildPlayground } from './playground-data.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const spec = JSON.parse(await readFile(path.join(root, 'public', 'openapi.json'), 'utf8'));
const reference = JSON.parse(await readFile(path.join(root, 'public', 'reference.json'), 'utf8'));

const data = buildPlayground(spec, reference);
const text = JSON.stringify(data);
await writeFile(path.join(root, 'public', 'playground.json'), text);
console.log(
	`[playground] wrote public/playground.json: ${Object.keys(data.operations).length} operations, ${data.steps.length} steps, ${data.devices.length} devices, ${Math.round(text.length / 1024)} KB`,
);
