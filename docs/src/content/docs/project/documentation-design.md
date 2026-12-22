---
title: Documentation design
description: Where the colours, type scale, dimensions and components of this site come from — every token was measured on linear.app, linear.app/docs, polar.sh and docs.polar.sh — and how to change them.
sidebar:
  order: 4
keywords: [design system, theme, linear, polar, css tokens, starlight, dark mode, typography, icon, favicon, logo]
---

This site is a [Starlight](https://starlight.astro.build) project whose entire
visual layer is replaced by one stylesheet, `docs/src/styles/theme.css`, and a
handful of component overrides. Nothing in it is approximated: the values were
read from the reference sites' own CSS custom properties and computed styles
(with Surfmonkey itself — `POST /api/v1/evaluate` against the live pages) and
copied verbatim. This page records the sources so the theme stays faithful when
it is edited.

## Sources

| Reference | What was taken from it |
| --- | --- |
| [linear.app](https://linear.app) | The dark palette (`--color-bg-*`, `--color-text-*`, `--color-border-*`, brand and accent), the type scale and weights (`--text-*`, `--title-*`, 400 / 510 / 590 / 680), radii, the 64px header with 32px round controls and the white pill button, the hero (64px / 510 headline, 44px pills, framed product window), two-column section headers (48px two-tone title, 24px description) and the footer grid. |
| [linear.app/docs](https://linear.app/docs) | The 280px sidebar: 12px / 510 group labels on 28px rows, 14px / 510 items on 32px rows with an 8px radius, the current page in white, the pinned footer block; the article column (650px, 32px / 590 title, 15px / 24px body in `#d0d6e0`, 24px and 20px headings with 56px above them, links underlined in `#62666d`), 13px table of contents, docs cards. |
| [polar.sh](https://polar.sh) | Two-tone headlines (white lead, muted continuation), white pill call-to-action, framed dark product panels, monospace figures. |
| [docs.polar.sh](https://docs.polar.sh) | The light palette (`#161616` / `#3e3e3e` / `#6f6f6f` / `#9e9e9e` on white, `#f2f2f2` surfaces, `#eeeeee` / `#dedede` / `#cecece` hairlines), the "Copy page" split button (34px, 12px radius) with its Markdown / ChatGPT / Claude menu, dark code blocks on light pages, 16px-radius tinted callouts, external-link arrows in the sidebar footer, the top navigation tabs. |

## Tokens

All tokens are `--sm-*` custom properties declared on `:root` (dark) and
`:root[data-theme='light']`; Starlight's own `--sl-*` variables are remapped
to them so built-in components pick the palette up automatically.

### Colour

| Token | Dark (Linear) | Light (Polar docs) | Used for |
| --- | --- | --- | --- |
| `--sm-bg` | `#08090a` | `#ffffff` | Page, header, sidebar |
| `--sm-bg-level-1` / `-2` / `-3` | `#0f1011` / `#141516` / `#191a1b` | `#fafafa` / `#f5f5f5` / `#f0f0f0` | Cards, panels, code frames, menus |
| `--sm-bg-translucent` | `rgba(255,255,255,.05)` | `rgba(0,0,0,.04)` | Hover states, inline code |
| `--sm-border` / `-strong` / `-stronger` | `#23252a` / `#34343a` / `#3e3e44` | `#eeeeee` / `#dedede` / `#cecece` | Hairlines, dividers |
| `--sm-border-translucent` | `rgba(255,255,255,.08)` | `rgba(0,0,0,.08)` | Card and frame outlines |
| `--sm-text` / `-secondary` / `-muted` / `-faint` | `#f7f8f8` / `#d0d6e0` / `#8a8f98` / `#62666d` | `#161616` / `#3e3e3e` / `#6f6f6f` / `#9e9e9e` | Headings / body / labels / hints |
| `--sm-brand` / `--sm-accent` / `--sm-accent-hover` | `#5e6ad2` / `#7170ff` / `#828fff` | `#7070ff` / `#7170ff` / `#8989f0` | Focus rings, selection, highlights |
| `--sm-btn-primary-bg` → hover | `#e5e5e6` → `#ffffff` | `#161616` → `#000000` | Pill buttons |
| `--sm-header-bg` / `--sm-header-border` | `rgba(11,11,11,.8)` / `rgba(255,255,255,.08)` | `rgba(255,255,255,.8)` / `rgba(0,0,0,.08)` | Blurred 64px header |
| `--sm-code-bg` / `--sm-code-border` / `--sm-code-header` | `#0f1011` / `#23252a` / `#141516` | same (code stays dark) | Expressive Code frames |
| `--sm-success` / `--sm-warning` / `--sm-danger` / `--sm-info` | `#27a644` / `#f0bf00` / `#eb5757` / `#4ea7fc` | `#009767` / `#b75000` / `#e40014` / `#1b74e4` | Method badges, callouts |

### Type

| Role | Value |
| --- | --- |
| Family | `"Inter Variable"` (self-hosted through `@fontsource-variable/inter`) with `font-feature-settings: "cv01", "ss03"`; mono `"Geist Mono Variable"` falling back to Berkeley Mono / SF Mono |
| Weights | 400 regular, 510 medium, 590 semibold, 680 bold (Linear's variable-font stops) |
| Body | 15px / 24px, letter-spacing −0.011em, colour `--sm-text-secondary` |
| Page title | 32px / 590, −0.022em (landing hero: 64px / 510) |
| Headings | h2 24px, h3 20px, h4 17px, all 590 with −0.012em and 56px / 48px of space above |
| Sidebar | labels 12px / 510, items 14px / 510 at −0.013em |
| Table of contents, footer, buttons | 13px (buttons 510) |
| Code | 13px blocks, 12px inline |

### Shape and layout

Radii 4 / 6 / 8 / 12 / 16px and `9999px` for every button; 1px hairlines
everywhere; header 64px; sidebar 280px; article 650px; landing page 1344px
with 46px outer padding; header controls 32px; hero buttons 44px; sidebar rows
32px; footer rows 28px. Shadows are reserved for floating surfaces (menus,
search) and use Linear's stacked `0 0 0 1px rgba(0,0,0,.6), 0 24px 48px -12px
rgba(0,0,0,.7)`.

## Components

| File | Replaces | Why |
| --- | --- | --- |
| `src/components/Header.astro` | Starlight `Header` | Linear's three-part bar: sidebar-width title column with a round search button, primary navigation, GitHub / theme circles and the white pill. |
| `src/components/SiteTitle.astro` | `SiteTitle` | Logo · divider · section name at 17px / 510. |
| `src/components/Sidebar.astro` | `Sidebar` | Appends the pinned footer links (OpenAPI document, `llms-full.txt`, GitHub, issues). |
| `src/components/PageTitle.astro` | `PageTitle` | Section label, title and Polar's "Copy page" split button. |
| `src/components/Hero.astro` | `Hero` | Two-tone headline, 44px pills, framed request/response panel, stats row. |
| `src/components/landing/*.astro` | — | Section headers, feature cards, pipeline, endpoint index and call-to-action used by `index.mdx`. |
| `src/components/Footer.astro` | `Footer` | Edit link / last updated, pagination and Linear's logo-plus-columns footer. |
| `src/components/ThemeProvider.astro` | `ThemeProvider` | Dark by default on first visit; the stored choice wins afterwards. |
| `src/components/MarkdownContent.astro` | `MarkdownContent` | Renders Mermaid diagrams client-side with the theme's colours and re-renders them on theme changes. |

Expressive Code is configured in `astro.config.mjs` with a single dark theme
and the frame colours above, so code blocks look the same in both colour
schemes, as they do on docs.polar.sh.

## The icon

The icon of Surfmonkey is one picture, `docs/src/assets/icon.png`: a white
monkey on a cyan tile, 1024 by 1024 pixels, with transparent corners. Every
other copy of it is made from that file:

| File | What it is |
| --- | --- |
| `src/assets/logo.svg`, `public/favicon.svg` | The picture as one path of vectors, for the header, the footer, the favicon, the cover of the handbook and the Helm chart. `scripts/trace-icon.py` writes both from the PNG. |
| `public/icon-192.png`, `icon-512.png`, `apple-touch-icon.png` | Made at every build by `scripts/api-reference/assets.mjs`. The touch icon has the tile to its edge, because iOS rounds the corners itself and paints what is transparent black. |
| `public/icon-maskable-512.png` | The same, for launchers that cut an icon to a shape of their own: the tile runs to the edge and the monkey stays in the middle 80 %. |
| `public/og.png` and the cards in `public/og/` | The logo drawn beside the name: from `logo.svg` in the fallback card, and as a copy of its paths in `scripts/og-card.html`. |
| `tools/picker/extension/icons/`, `internal/api/docs_icon.png` | The icons of the browser extension (16, 32, 48 and 128 pixels) and the favicon of the API reference page that the server serves (64). `node scripts/icons.mjs` writes them. |
| `assets/newfoundcodes-surfmonkey.png` | The picture itself, byte for byte, in the assets folder at the root of the repository: the logo at the top of `README.md`. `node scripts/icons.mjs` copies it. |

To change the icon, replace `icon.png`, run `node scripts/icons.mjs` and
`python3 scripts/trace-icon.py` (it needs `pip install potracer numpy pillow`),
and paste the new `<rect>` and `<path>` of `logo.svg` into the brand block of
`scripts/og-card.html`. `npm test` says which copy is not the picture any more:
`scripts/icons.test.mjs` holds the vector files and the cards to the PNG, the
extension and server icons to their sizes, and the logo of the README to the file itself.

## Changing the theme

1. Edit the tokens at the top of `theme.css`; every component reads them, so
   a palette change needs no other edit.
2. Keep the Starlight remap block in sync when adding a token that a built-in
   component should use.
3. A light token is in `src/styles/print.css` too, which is the palette of
   paper and has no theme attribute to read. Change it in both; `npm test`
   says when they differ.
4. Run `npm run dev` and compare against the reference sites — Surfmonkey can
   take the screenshots for you:

   ```sh
   curl -X POST localhost:9876/api/v1/screenshot \
     -H 'Content-Type: application/json' \
     -d '{"url":"http://127.0.0.1:4321/getting-started/introduction/","viewport":{"width":1440,"height":900}}' \
     -o surfmonkey-docs.png
   curl -X POST localhost:9876/api/v1/screenshot \
     -H 'Content-Type: application/json' \
     -d '{"url":"https://linear.app/docs","viewport":{"width":1440,"height":900}}' \
     -o linear-docs.png
   ```

5. `npm run check` type-checks the components and `npm run build` must finish
   without warnings; CI builds the site on every pull request.
