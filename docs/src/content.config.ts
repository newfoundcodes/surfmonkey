import { defineCollection, z } from 'astro:content';
import type { ZodObject, ZodOptional, ZodString } from 'astro/zod';
import { docsLoader, i18nLoader } from '@astrojs/starlight/loaders';
import { docsSchema, i18nSchema } from '@astrojs/starlight/schema';
import english from './content/i18n/en.json';

/**
 * One optional string for each key of en.json. The keys are read from the file when the schema is built and typed from it,
 * so that `Astro.locals.t('sm.nav.docs')` is checked against the file and a key that is not in it is a type error.
 */
const words = z.object(Object.fromEntries(Object.keys(english).map((key) => [key, z.string().optional()]))) as unknown as ZodObject<{
	[K in keyof typeof english]: ZodOptional<ZodString>;
}>;

export const collections = {
	docs: defineCollection({
		loader: docsLoader(),
		schema: docsSchema({
			extend: z.object({
				/** Short keyword list added to <meta name="keywords"> and JSON-LD. */
				keywords: z.array(z.string()).optional(),
				/** Marks generated pages so the UI can show where the content comes from. */
				generated: z.enum(['openapi', 'reference']).optional(),
				/** On a translation: the digest of the English page it was made from (scripts/i18n.mjs --sync), to tell when it is stale. */
				sourceDigest: z.string().optional(),
			}),
		}),
	}),
	i18n: defineCollection({
		loader: i18nLoader(),
		schema: i18nSchema({
			// The words of the components of this site, which Starlight does not have, are the `sm.*` keys of
			// src/content/i18n/<language>.json. English is the list of keys; src/i18n.test.mjs holds every other
			// language to the same keys, because a schema that drops what it does not know would not.
			extend: words,
		}),
	}),
};
