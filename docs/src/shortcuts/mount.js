import { actionFor, headingUrl, isTypingTarget, nextTheme } from './logic.js';

/**
 * Wires the shortcuts and the "copy link" button of the headings to the page. What the page has to have is what Starlight and
 * Shortcuts.astro render: the button that opens the search, the previous and next links of the pagination, the theme select,
 * the dialog of the help and the live region that says what was done (it also carries the words, in the language of the page).
 *
 * @param {Window} [win]
 */
export function mount(win = window) {
	const doc = win.document;
	if (win.__smShortcuts) return;
	win.__smShortcuts = true;

	const words = () => doc.getElementById('sm-announcer')?.dataset ?? {};
	const say = (text) => {
		const region = doc.getElementById('sm-announcer');
		if (region && text) region.textContent = text;
	};

	// Offer the shortcut to assistive technology next to the one that Starlight offers (Ctrl+K).
	const searchButton = doc.querySelector('button[data-open-modal]');
	if (searchButton) {
		const keys = (searchButton.getAttribute('aria-keyshortcuts') || '').split(/\s+/).filter(Boolean);
		if (!keys.includes('/')) searchButton.setAttribute('aria-keyshortcuts', [...keys, '/'].join(' '));
	}

	const actions = {
		search() {
			const button = doc.querySelector('button[data-open-modal]');
			if (!button || button.disabled) return false;
			button.click();
			focusSearchField(doc, win);
			return true;
		},
		previous: () => follow(doc, 'prev'),
		next: () => follow(doc, 'next'),
		theme() {
			const target = nextTheme(doc.documentElement.dataset.theme);
			const selects = doc.querySelectorAll('starlight-theme-select select');
			if (selects.length > 0) {
				// The select is what Starlight listens to: it stores the choice and sets the theme of the page.
				for (const select of selects) select.value = target;
				selects[0].dispatchEvent(new win.Event('change', { bubbles: true }));
			} else {
				doc.documentElement.dataset.theme = target;
				try {
					win.localStorage.setItem('starlight-theme', target);
				} catch {
					// A browser that keeps nothing still shows the theme until the next page.
				}
			}
			say(words()[target === 'light' ? 'themeLight' : 'themeDark']);
			return true;
		},
		help() {
			const dialog = doc.getElementById('sm-shortcuts');
			if (!dialog || typeof dialog.showModal !== 'function') return false;
			dialog.showModal();
			return true;
		},
	};

	doc.addEventListener('keydown', (event) => {
		const action = actionFor(event, {
			typing: isTypingTarget(event.target) || isTypingTarget(doc.activeElement),
			dialogOpen: doc.querySelector('dialog[open]') !== null,
		});
		if (action && actions[action]()) event.preventDefault();
	});

	// A click on the backdrop of the help closes it, like Escape does.
	doc.getElementById('sm-shortcuts')?.addEventListener('click', (event) => {
		if (event.target === event.currentTarget) event.currentTarget.close();
	});

	// The link of a heading goes to the heading, as it did, and is on the clipboard as well.
	const label = words().copyLink;
	for (const anchor of doc.querySelectorAll('a.sl-anchor-link')) {
		if (label) anchor.setAttribute('title', label);
	}
	doc.addEventListener('click', async (event) => {
		const anchor = event.target instanceof win.Element ? event.target.closest('a.sl-anchor-link') : null;
		if (!anchor || event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
		const copied = await copyText(win, headingUrl(anchor.getAttribute('href') || '', win.location.href));
		const done = copied ? words().copied : words().copyFailed;
		anchor.dataset.feedback = done || '';
		say(done);
		win.setTimeout(() => {
			delete anchor.dataset.feedback;
		}, 1600);
	});
}

/**
 * Puts the cursor in the field of the search. The field is made by Pagefind when the page is idle, and a person can press the key
 * before that; and when it is made it is not at once a thing that takes the cursor. So this tries until the field has it, for a
 * few seconds, and gives up when the dialog is closed again.
 */
function focusSearchField(doc, win) {
	const root = doc.querySelector('site-search');
	if (!root) return;
	const dialog = root.querySelector('dialog');
	const started = win.performance.now();
	const attempt = () => {
		if (dialog && !dialog.open) return;
		const field = root.querySelector('input');
		if (field) {
			field.focus();
			if (doc.activeElement === field) return;
		}
		if (win.performance.now() - started < 3000) win.setTimeout(attempt, 50);
	};
	attempt();
}

/** Follows the link of the pagination, and says whether the page has one. */
function follow(doc, rel) {
	const link = doc.querySelector(`.pagination-links a[rel="${rel}"]`);
	if (!link) return false;
	link.click();
	return true;
}

/** Puts text on the clipboard, with the old way for the pages that are not in a secure context (a preview on a LAN address). */
async function copyText(win, text) {
	try {
		if (win.navigator.clipboard && typeof win.navigator.clipboard.writeText === 'function') {
			await win.navigator.clipboard.writeText(text);
			return true;
		}
	} catch {
		// Refused (no permission, no focus): try the other way.
	}
	const doc = win.document;
	const field = doc.createElement('textarea');
	field.value = text;
	field.setAttribute('readonly', '');
	field.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
	doc.body.append(field);
	field.select();
	let ok = false;
	try {
		ok = doc.execCommand('copy');
	} catch {
		ok = false;
	}
	field.remove();
	return ok;
}
