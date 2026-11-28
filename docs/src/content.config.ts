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
	i18n: defineCollection({
		loader: i18nLoader(),
		schema: i18nSchema({
			// The words of the components of this site, which Starlight does not have (src/content/i18n/<language>.json).
			extend: z.object({
				'sm.shortcuts.title': z.string().optional(),
				'sm.shortcuts.search': z.string().optional(),
				'sm.shortcuts.previous': z.string().optional(),
				'sm.shortcuts.next': z.string().optional(),
				'sm.shortcuts.theme': z.string().optional(),
				'sm.shortcuts.help': z.string().optional(),
				'sm.shortcuts.note': z.string().optional(),
				'sm.shortcuts.close': z.string().optional(),
				'sm.shortcuts.themeLight': z.string().optional(),
				'sm.shortcuts.themeDark': z.string().optional(),
				'sm.heading.copyLink': z.string().optional(),
				'sm.heading.copied': z.string().optional(),
				'sm.heading.copyFailed': z.string().optional(),
			}),
		}),
	}),
};
