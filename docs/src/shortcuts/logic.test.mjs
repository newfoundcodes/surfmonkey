import assert from 'node:assert/strict';
import { test } from 'node:test';
import { SHORTCUTS, actionFor, headingTitle, headingUrl, isTypingTarget, nextTheme } from './logic.js';

const key = (k, extra = {}) => ({ key: k, ...extra });

test('every shortcut has its own key and an action', () => {
	assert.deepEqual(
		SHORTCUTS.map((s) => s.key),
		['/', '[', ']', 't', '?'],
	);
	assert.equal(new Set(SHORTCUTS.map((s) => s.key)).size, SHORTCUTS.length);
	assert.equal(new Set(SHORTCUTS.map((s) => s.action)).size, SHORTCUTS.length);
	assert.throws(() => {
		'use strict';
		SHORTCUTS[0].key = 'x';
	}, TypeError);
});

test('a key is an action', () => {
	assert.equal(actionFor(key('/')), 'search');
	assert.equal(actionFor(key('[')), 'previous');
	assert.equal(actionFor(key(']')), 'next');
	assert.equal(actionFor(key('t')), 'theme');
	assert.equal(actionFor(key('T')), 'theme');
	assert.equal(actionFor(key('?', { shiftKey: true })), 'help');
});

test('other keys are nobody’s business', () => {
	for (const k of ['a', 'Enter', 'Escape', 'ArrowLeft', '{', '}', '\\', 'k', '1', ' ', 'Tab', 'Dead']) {
		assert.equal(actionFor(key(k)), null, k);
	}
	assert.equal(actionFor(null), null);
	assert.equal(actionFor({}), null);
	assert.equal(actionFor({ key: 5 }), null);
});

test('a key with a modifier belongs to the browser', () => {
	for (const mod of ['ctrlKey', 'metaKey', 'altKey']) {
		for (const k of ['/', '[', ']', 't', '?']) {
			assert.equal(actionFor(key(k, { [mod]: true })), null, `${mod}+${k}`);
		}
	}
	// Ctrl+K opens the search by itself, and Ctrl+T opens a tab.
	assert.equal(actionFor(key('k', { ctrlKey: true })), null);
});

test('AltGr is how some layouts type [ and ]', () => {
	// Windows reports AltGr as Ctrl and Alt together, and says so.
	const altGr = { ctrlKey: true, altKey: true, getModifierState: (name) => name === 'AltGraph' };
	assert.equal(actionFor(key('[', altGr)), 'previous');
	assert.equal(actionFor(key(']', altGr)), 'next');
	// Ctrl and Alt without it are still the browser's.
	assert.equal(actionFor(key('[', { ctrlKey: true, altKey: true, getModifierState: () => false })), null);
});

test('a key that someone is typing, composing or holding down is not taken', () => {
	assert.equal(actionFor(key('/'), { typing: true }), null);
	assert.equal(actionFor(key('/'), { dialogOpen: true }), null);
	assert.equal(actionFor(key('/', { isComposing: true })), null);
	assert.equal(actionFor(key(']', { repeat: true })), null);
	assert.equal(actionFor(key('/', { defaultPrevented: true })), null);
});

test('what takes keys as text', () => {
	const el = (tagName, extra = {}) => ({ tagName, isContentEditable: false, getAttribute: () => null, ...extra });
	for (const tag of ['INPUT', 'TEXTAREA', 'SELECT']) assert.equal(isTypingTarget(el(tag)), true, tag);
	assert.equal(isTypingTarget(el('DIV', { isContentEditable: true })), true);
	for (const role of ['textbox', 'searchbox', 'combobox', 'spinbutton']) {
		assert.equal(isTypingTarget(el('DIV', { getAttribute: (n) => (n === 'role' ? role : null) })), true, role);
	}
	for (const tag of ['BODY', 'A', 'BUTTON', 'MAIN', 'H2', 'PRE']) assert.equal(isTypingTarget(el(tag)), false, tag);
	assert.equal(isTypingTarget(el('DIV', { getAttribute: () => 'button' })), false);
	assert.equal(isTypingTarget(null), false);
	assert.equal(isTypingTarget(undefined), false);
	assert.equal(isTypingTarget({ tagName: 'DIV' }), false);
});

test('the theme that is shown is switched to the other', () => {
	assert.equal(nextTheme('light'), 'dark');
	assert.equal(nextTheme('dark'), 'light');
	// Before a theme is known, the first press goes to the one that the page is not in by default.
	assert.equal(nextTheme(undefined), 'light');
});

test('the link of a heading is the page and its fragment, and nothing else', () => {
	const base = 'https://surfmonkey.newfoundcodes.com/guides/screenshots/?utm_source=x#top';
	assert.equal(headingUrl('#full-page', base), 'https://surfmonkey.newfoundcodes.com/guides/screenshots/#full-page');
	assert.equal(headingUrl('#espa%C3%B1ol', 'https://x.test/es/a/'), 'https://x.test/es/a/#espa%C3%B1ol');
	assert.equal(headingUrl('/other/#x', base), 'https://surfmonkey.newfoundcodes.com/other/#x');
	assert.equal(headingUrl('#a', 'http://127.0.0.1:4321/surfmonkey/x/'), 'http://127.0.0.1:4321/surfmonkey/x/#a');
});

test('the title of a heading is read from the name of its link', () => {
	assert.equal(headingTitle('Section titled “Full page”'), 'Full page');
	assert.equal(headingTitle('Sección titulada «Página completa»'), 'Página completa');
	assert.equal(headingTitle('Section titled "Plain quotes"'), 'Plain quotes');
	assert.equal(headingTitle('no quotes here', 'Fallback'), 'Fallback');
	assert.equal(headingTitle('  no quotes here  '), 'no quotes here');
	assert.equal(headingTitle(undefined, 'x'), 'x');
});
