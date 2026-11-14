import { defineCollection, z } from 'astro:content';
import { docsLoader, i18nLoader } from '@astrojs/starlight/loaders';
import { docsSchema, i18nSchema } from '@astrojs/starlight/schema';

export const collections = {
	docs: defineCollection({
		loader: docsLoader(),
		schema: docsSchema({
			extend: z.object({
				/** Short keyword list added to <meta name="keywords"> and JSON-LD. */
				keywords: z.array(z.string()).optional(),
				/** Marks generated pages so the UI can show where the content comes from. */
				generated: z.enum(['openapi', 'reference']).optional(),
			}),
		}),
	}),
	i18n: defineCollection({ loader: i18nLoader(), schema: i18nSchema() }),
};
