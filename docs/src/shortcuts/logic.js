/**
 * The keyboard shortcuts of the documentation and the "copy link" button of the headings.
 *
 * Everything that decides something is here, as functions of plain values, so that it is tested without a browser
 * (logic.test.mjs); mount.js is the part that touches the page.
 */

/**
 * The shortcuts, in the order that the help lists them. A key is what `KeyboardEvent.key` says, and the action is what mount.js
 * does for it.
 */
export const SHORTCUTS = Object.freeze([
	Object.freeze({ key: '/', action: 'search' }),
	Object.freeze({ key: '[', action: 'previous' }),
	Object.freeze({ key: ']', action: 'next' }),
	Object.freeze({ key: 't', action: 'theme' }),
	Object.freeze({ key: '?', action: 'help' }),
]);

const BY_KEY = new Map(SHORTCUTS.map((s) => [s.key, s.action]));

const TYPING_TAGS = new Set(['INPUT', 'TEXTAREA', 'SELECT']);
const TYPING_ROLES = new Set(['textbox', 'searchbox', 'combobox', 'spinbutton']);

/** Whether the element takes keys as text, so that a shortcut would take them from the person who is typing. */
export function isTypingTarget(el) {
	if (!el || typeof el !== 'object') return false;
	if (TYPING_TAGS.has(el.tagName)) return true;
	if (el.isContentEditable) return true;
	const role = typeof el.getAttribute === 'function' ? el.getAttribute('role') : null;
	return role !== null && TYPING_ROLES.has(role);
}

/**
 * The action of a key press, or null when the key is not for the documentation: a key with a modifier belongs to the browser
 * or the system (except AltGr, which is how some layouts type [ and ]), a key that is typed into a field belongs to the field,
 * and nothing is taken while a dialog is open, which is where the search and the help are.
 *
 * @param {{key?: string, ctrlKey?: boolean, metaKey?: boolean, altKey?: boolean, defaultPrevented?: boolean, isComposing?: boolean, repeat?: boolean, getModifierState?: (name: string) => boolean}} event
 * @param {{typing?: boolean, dialogOpen?: boolean}} [state]
 * @returns {string | null}
 */
export function actionFor(event, state = {}) {
	if (!event || typeof event.key !== 'string') return null;
	if (event.defaultPrevented || event.isComposing || event.repeat) return null;
	const altGraph = typeof event.getModifierState === 'function' && event.getModifierState('AltGraph') === true;
	if (!altGraph && (event.ctrlKey || event.metaKey || event.altKey)) return null;
	if (state.typing || state.dialogOpen) return null;
	// Caps Lock turns t into T.
	const key = event.key === 'T' ? 't' : event.key;
	return BY_KEY.get(key) ?? null;
}

/** The theme that the shortcut switches to, from the one that is shown. */
export function nextTheme(shown) {
	return shown === 'light' ? 'dark' : 'light';
}

/**
 * The address that a "copy link" button of a heading copies: the page with the fragment of the heading, without the query
 * string that a preview or a campaign may have put on it.
 */
export function headingUrl(href, base) {
	const url = new URL(href, base);
	url.search = '';
	return url.href;
}

/** The title of the heading that a link points at, from the accessible name that Starlight gives the link ("Section titled “X”"). */
export function headingTitle(label, fallback = '') {
	const text = String(label ?? '').trim();
	const match = /[“"„«]([^”"»]+)[”"»]\s*$/.exec(text);
	return match ? match[1] : fallback || text;
}
