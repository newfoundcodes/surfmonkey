/**
 * The feedback buttons and the search statistics of the documentation.
 *
 * What they send, to whom and when is decided here, as functions of plain values, so that it is tested without a browser
 * (logic.test.mjs); mount.js is the part that touches the page. The collector that takes what they send is
 * tools/docsfeedback, and it applies the same rules again (a second lock): the page is the first one.
 */

export const MAX_COMMENT = 500;
export const MAX_QUERY = 100;
export const MIN_QUERY = 2;
/** The most searches that one visit to a page reports: a reader who tries ten spellings is one reader. */
export const MAX_SEARCHES_PER_VIEW = 5;
/** How long the field has to be left alone before the search in it is looked at, in milliseconds. */
export const SETTLE_MS = 1200;
/** How often the search is looked at while it is waited for. */
export const POLL_MS = 250;
/** How long a search is waited for before it is given up on and not reported. */
export const GIVE_UP_MS = 8000;

/**
 * The address of the collector that the site was built for (DOCS_FEEDBACK_URL), or an empty string when there is none or it is
 * not one that a page may send to: it has to be https, except for a collector on this machine, and has no credentials, query
 * string or fragment. The result has no trailing slash. An empty string means the site has no buttons and sends nothing.
 *
 * @param {unknown} value
 * @returns {string}
 */
export function feedbackEndpoint(value) {
	if (typeof value !== 'string' || value.trim() === '') return '';
	let url;
	try {
		url = new URL(value.trim());
	} catch {
		return '';
	}
	const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
	if (url.protocol !== 'https:' && !(url.protocol === 'http:' && local)) return '';
	if (url.username || url.password || url.search || url.hash) return '';
	return url.origin + url.pathname.replace(/\/+$/, '');
}

/**
 * Whether the reader's browser says not to track it: Do Not Track in any of the places that browsers have put it, or Global Privacy
 * Control. The page shows no buttons and sends nothing then, and the collector would not keep it if it did.
 *
 * @param {{doNotTrack?: unknown, msDoNotTrack?: unknown, globalPrivacyControl?: unknown}} [nav]
 * @param {{doNotTrack?: unknown}} [win]
 */
export function trackingRefused(nav = {}, win = {}) {
	if (nav.globalPrivacyControl === true) return true;
	return [nav.doNotTrack, nav.msDoNotTrack, win.doNotTrack].some((value) => value === '1' || value === 'yes');
}

const EMAIL = /[^\s@]+@[^\s@]+\.[^\s@]+/;
const DIGITS = /[0-9]{6,}/;

/**
 * Whether text has in it what a reader does not mean to send to statistics: an address of e-mail, a number of six digits or more,
 * or a word of twenty characters or more with letters and digits in it (a key, a token). Wide on purpose: a false alarm drops a
 * search, a miss keeps a secret. tools/docsfeedback has the same rule.
 *
 * @param {string} text
 */
export function looksPrivate(text) {
	if (EMAIL.test(text) || DIGITS.test(text)) return true;
	return text.split(/\s+/).some((word) => word.length >= 20 && /\p{Nd}/u.test(word) && /\p{L}/u.test(word));
}

const lengthOf = (text) => [...text].length;

/**
 * What a reader searched for, in the form that is sent: spaces collapsed, lower case. Null when it is too short or too long, has a
 * control character in it, or looks private.
 *
 * @param {unknown} query
 * @returns {string | null}
 */
export function normalizeQuery(query) {
	if (typeof query !== 'string') return null;
	const text = query.trim().replace(/\s+/g, ' ').toLowerCase();
	const length = lengthOf(text);
	if (length < MIN_QUERY || length > MAX_QUERY) return null;
	if (/\p{Cc}/u.test(text) || looksPrivate(text)) return null;
	return text;
}

/**
 * The body of a vote. A comment goes with a "no" only, is trimmed and cut to the length the collector takes, and is left out when it is
 * empty. The page is the path of the page, never the address with its query string or fragment.
 *
 * @param {{page: string, helpful: boolean, lang?: string, comment?: string}} input
 */
export function votePayload({ page, helpful, lang, comment }) {
	const body = { page: String(page).split(/[?#]/)[0], helpful: helpful === true };
	if (lang) body.lang = lang;
	const text = typeof comment === 'string' ? [...comment.trim()].slice(0, MAX_COMMENT).join('') : '';
	if (!helpful && text !== '') body.comment = text;
	return body;
}

/**
 * The body of a search, or null when it is not to be sent (see normalizeQuery). The number of results is how many the search showed.
 *
 * @param {{query: unknown, results: number, lang?: string}} input
 */
export function searchPayload({ query, results, lang }) {
	const text = normalizeQuery(query);
	if (text === null || !Number.isFinite(results)) return null;
	const body = { query: text, results: Math.max(0, Math.min(10000, Math.trunc(results))) };
	if (lang) body.lang = lang;
	return body;
}

/** Whether a search is reported: not when the visit has already reported its share, and not the same words twice. */
export function shouldReport(reported, query) {
	return reported.length < MAX_SEARCHES_PER_VIEW && !reported.includes(query);
}

/**
 * Whether the search in the box has settled and can be read: the field was left alone for SETTLE_MS, nothing is loading, and the
 * last two looks at the results agree. The first look at a search is never enough, because the results of the words that were typed
 * a moment ago are on the screen until the new ones replace them.
 *
 * @param {{now: number, lastInputAt: number, sample: {value: string, results: number, busy: boolean, message?: string}, previous?: {value: string, results: number, busy: boolean, message?: string} | null}} look
 */
export function searchSettled({ now, lastInputAt, sample, previous }) {
	if (now - lastInputAt < SETTLE_MS || sample.busy || !previous || previous.busy) return false;
	return sample.value === previous.value && sample.results === previous.results && (sample.message ?? '') === (previous.message ?? '');
}

/** The steps of the buttons, as a table: what each event does in each state. A state that does not have the event stays as it is. */
const STEPS = {
	// A "yes" is sent at once. A "no" is held while the reader says what was wrong, and sent when they send it, skip it or leave.
	ask: { yes: 'sending', no: 'comment' },
	comment: { send: 'sending', skip: 'sending', leave: 'closed' },
	sending: { sent: 'thanks', failed: 'failed' },
	failed: { retry: 'sending' },
};

/**
 * @param {'ask' | 'comment' | 'sending' | 'failed' | 'thanks' | 'closed'} state
 * @param {'yes' | 'no' | 'send' | 'skip' | 'leave' | 'sent' | 'failed' | 'retry'} event
 */
export function nextState(state, event) {
	return STEPS[state]?.[event] ?? state;
}
