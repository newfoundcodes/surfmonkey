import assert from 'node:assert/strict';
import test from 'node:test';
import { OG, ogCard, ogTags } from './og.mjs';

const cards = {
  '/': { image: '/og/index-0123456789.png', title: 'Home' },
  '/guides/x/': { image: '/og/guides-x-abcdef0123.png', title: 'X' },
};

test('the card of a page is the one that the list holds for its address', () => {
  assert.equal(ogCard(cards, '/guides/x/'), cards['/guides/x/']);
  assert.equal(ogCard(cards, '/'), cards['/']);
  assert.equal(ogCard(cards, '/guides/y/'), undefined, 'a page that has none');
  assert.equal(ogCard(cards, '/guides/x'), undefined, 'an address is the address of the page, with its slash');
});

test('a build that drew no cards has no list, and no page has a card', () => {
  assert.equal(ogCard(undefined, '/'), undefined);
  assert.equal(ogCard({}, '/'), undefined);
});

test('a page called like a property of every object has no card either', () => {
  for (const name of ['constructor', '__proto__', 'toString', 'hasOwnProperty']) assert.equal(ogCard(cards, name), undefined, name);
});

test('the head of a page names its card for Open Graph and for Twitter, with its size and what it shows', () => {
  const url = 'https://surfmonkey.newfoundcodes.com/og/guides-x-abcdef0123.png';
  const tags = ogTags({ url, alt: 'X — Surfmonkey Documentation' });
  const by = (key, value) => tags.filter((t) => t.attrs[key] === value).map((t) => t.attrs.content);
  assert.deepEqual(by('property', 'og:image'), [url]);
  assert.deepEqual(by('name', 'twitter:image'), [url]);
  assert.deepEqual(by('property', 'og:image:type'), ['image/png']);
  assert.deepEqual(by('property', 'og:image:width'), ['1200']);
  assert.deepEqual(by('property', 'og:image:height'), ['630']);
  assert.deepEqual(by('property', 'og:image:alt'), ['X — Surfmonkey Documentation']);
  assert.deepEqual(by('name', 'twitter:image:alt'), ['X — Surfmonkey Documentation']);
  assert.ok(tags.every((t) => t.tag === 'meta'));
  assert.equal(tags.length, 7, 'and nothing twice, which a crawler may read the first or the last of');
  for (const t of tags) assert.equal(typeof t.attrs.content, 'string', 'a head entry holds text');
});

test('the one image of the site is a PNG of the size that every card is', () => {
  assert.equal(OG.fallback, '/og.png');
  assert.equal(OG.width / OG.height, 1200 / 630);
  assert.ok(OG.fallbackAlt.length > 0);
  assert.equal(OG.dir, '/og');
  assert.ok(Object.isFrozen(OG));
});
