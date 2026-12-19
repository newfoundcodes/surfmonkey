#!/usr/bin/env node
/**
 * Generates the API reference and the catalogue pages of the documentation
 * from the committed machine readable documents:
 *
 *   public/openapi.json   → src/content/docs/api/endpoints/<tag>.md
 *   public/reference.json → src/content/docs/reference/<catalogue>.md
 *
 * It also mirrors the files at the root of the repository as pages of the project
 * section, makes the PNG icons from the icon of Surfmonkey (src/assets/icon.png)
 * and draws the Open Graph image from SVG, so that no copy of them has to be
 * committed. Generated files are listed in .gitignore files written next to
 * them. Run with `npm run generate` (the build does it too).
 *
 * The work is in scripts/api-reference/, one module for each kind of page
 * (endpoints, reference, project, assets) and the helpers that they share
 * (markdown, schema); each module writes its Markdown with functions that take
 * the document and return the text, which scripts/api-reference/*.test.mjs hold
 * to what the pages should say. This file only says where the site is.
 */
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { generate } from './api-reference/index.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const { endpoints, reference, project, assets } = await generate({ root });
console.log(`[generate] ${endpoints.length} endpoint pages, ${reference.length} reference pages, ${project.length} project pages, ${assets.length} assets`);
