/**
 * The social card of a page: the image that a link to the page shows where it is shared.
 *
 * scripts/og-images.mjs draws a card for every page, with Surfmonkey, and writes the list of them to
 * src/generated/og-cards.json; the route middleware (routeData.ts) reads the list and puts the card of the page in the
 * head of the page. A page that has no card, and every page when no card was drawn (a build without a server), shows
 * the one image of the site, /og.png.
 *
 * What is here is what the script, the middleware and their tests have to agree on, and nothing else.
 */

export const OG = Object.freeze({
  /** The size that Open Graph and Twitter cards are shown at (1.91:1). */
  width: 1200,
  height: 630,
  type: 'image/png',
  /** Where the cards are served, under the root of the site. */
  dir: '/og',
  /** The one image of the site, drawn at build time from an SVG (scripts/generate-api-reference.mjs). */
  fallback: '/og.png',
  fallbackAlt: 'Surfmonkey — headless Chromium as an HTTP API',
});

/**
 * The card that the list holds for the page at `pagePath` (`/guides/x/`, `/es/` for the Spanish home page), or
 * undefined. `cards` is the `pages` of the list.
 */
export function ogCard(cards, pagePath) {
  return cards && Object.hasOwn(cards, pagePath) ? cards[pagePath] : undefined;
}

/**
 * The tags of a page for its card: Open Graph's and Twitter's, which both read the image and its description, and the
 * size, which lets a platform lay the card out without fetching it first.
 *
 * @param {{ url: string, alt: string }} card the absolute address of the image and what it shows
 * @returns {Array<{ tag: 'meta', attrs: Record<string, string> }>}
 */
export function ogTags({ url, alt }) {
  return [
    { tag: 'meta', attrs: { property: 'og:image', content: url } },
    { tag: 'meta', attrs: { property: 'og:image:type', content: OG.type } },
    { tag: 'meta', attrs: { property: 'og:image:width', content: String(OG.width) } },
    { tag: 'meta', attrs: { property: 'og:image:height', content: String(OG.height) } },
    { tag: 'meta', attrs: { property: 'og:image:alt', content: alt } },
    { tag: 'meta', attrs: { name: 'twitter:image', content: url } },
    { tag: 'meta', attrs: { name: 'twitter:image:alt', content: alt } },
  ];
}
