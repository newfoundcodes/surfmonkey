import {
	GIVE_UP_MS,
	POLL_MS,
	nextState,
	searchPayload,
	searchSettled,
	shouldReport,
	trackingRefused,
	votePayload,
} from './logic.js';

/**
 * Wires the feedback buttons and the statistics of the search to the page. What the page has to have is what Feedback.astro
 * renders: an element with data-sm-feedback and the address of the collector (data-endpoint), hidden, and inside it the buttons.
 *
 * It does nothing for a browser that says Do Not Track or Global Privacy Control, and the element stays hidden. What it sends
 * is one request to the collector, with no cookie, no referrer and no header that the browser does not have to send: a vote
 * when a reader presses a button (a "no" when they have said what was wrong, skipped it or left the page), and a search when
 * the reader has stopped typing in the search box and the results have settled.
 *
 * @param {Window} [win]
 */
export function mount(win = window) {
	const doc = win.document;
	const root = doc.querySelector('[data-sm-feedback]');
	if (!root || win.__smFeedback) return;
	win.__smFeedback = true;
	const endpoint = root.dataset.endpoint;
	if (!endpoint || trackingRefused(win.navigator, win)) return;

	const lang = doc.documentElement.lang || undefined;
	const page = () => win.location.pathname;

	/** One request to the collector. It resolves to whether it was taken. */
	async function send(kind, body) {
		try {
			// A request that a browser makes without asking first (no preflight), which is what lets it go while a page is being left.
			const response = await win.fetch(`${endpoint}/v1/${kind}`, {
				method: 'POST',
				body: JSON.stringify(body),
				headers: { 'Content-Type': 'text/plain;charset=UTF-8' },
				keepalive: true,
				credentials: 'omit',
				referrerPolicy: 'no-referrer',
				cache: 'no-store',
				mode: 'cors',
			});
			return response.ok;
		} catch {
			return false;
		}
	}

	mountButtons(win, root, { send, page, lang });
	mountSearch(win, { send, lang });
	root.hidden = false;
}

function mountButtons(win, root, { send, page, lang }) {
	const doc = win.document;
	const ask = root.querySelector('.sm-feedback-ask');
	if (!ask) return;
	const form = root.querySelector('.sm-feedback-comment');
	const text = root.querySelector('#sm-feedback-text');
	const status = root.querySelector('.sm-feedback-status');
	const retry = root.querySelector('[data-retry]');
	const buttons = [...ask.querySelectorAll('[data-vote]')];

	let state = 'ask';
	/** What is to be sent when the vote is: the answer, and the comment when there is one. */
	let held = null;

	const say = (message) => {
		status.textContent = message;
	};

	/** Sends the held vote. The state is "sending" when it is called, and is "thanks" or "failed" when it is done. */
	async function flush() {
		retry.hidden = true;
		say('');
		const ok = await send('feedback', held);
		state = nextState(state, ok ? 'sent' : 'failed');
		form.hidden = true;
		if (ok) {
			say(status.dataset.thanks);
			// The button that had the focus is gone; the message is where a reader of the screen is told, and where the keyboard continues.
			status.focus({ preventScroll: true });
		} else {
			say(status.dataset.failed);
			retry.hidden = false;
			retry.focus({ preventScroll: true });
		}
	}

	const vote = (helpful) => {
		const next = nextState(state, helpful ? 'yes' : 'no');
		if (next === state) return;
		state = next;
		for (const button of buttons) {
			button.disabled = true;
			button.setAttribute('aria-pressed', String(button.dataset.vote === (helpful ? 'yes' : 'no')));
		}
		held = votePayload({ page: page(), helpful, lang });
		if (state === 'sending') {
			void flush();
		} else {
			form.hidden = false;
			text.focus();
		}
	};

	for (const button of buttons) button.addEventListener('click', () => vote(button.dataset.vote === 'yes'));

	form.addEventListener('submit', (event) => {
		event.preventDefault();
		if (state !== 'comment') return;
		state = nextState(state, 'send');
		held = votePayload({ page: page(), helpful: false, lang, comment: text.value });
		void flush();
	});
	root.querySelector('[data-skip]').addEventListener('click', () => {
		if (state !== 'comment') return;
		state = nextState(state, 'skip');
		void flush();
	});
	retry.addEventListener('click', () => {
		const next = nextState(state, 'retry');
		if (next === state) return;
		state = next;
		void flush();
	});

	// A reader who pressed "no" and went away without sending or skipping has still voted: the answer goes with the page, but not
	// what is half typed in the box, which they did not send. Only the page being left counts: a reader who goes to another tab
	// to look something up has not left, and comes back to a box that still works. A page that is brought back by the Back button
	// says that the answer was taken, not a form that does nothing.
	const leave = () => {
		if (state !== 'comment') return;
		state = nextState(state, 'leave');
		void send('feedback', held);
		form.hidden = true;
		say(status.dataset.thanks);
	};
	win.addEventListener('pagehide', leave);
}

/** The search box of the site (Pagefind's, in the dialog that Starlight opens): the field, the results and the line over them. */
const FIELD = '.pagefind-ui__search-input';
const RESULT = '.pagefind-ui__result:not(.pagefind-ui__loading)';
const LOADING = '.pagefind-ui__loading';
const MESSAGE = '.pagefind-ui__message';

function mountSearch(win, { send, lang }) {
	const doc = win.document;
	const reported = [];
	let lastInputAt = 0;
	let timer = 0;

	const look = (field) => ({
		value: field.value,
		results: doc.querySelectorAll(RESULT).length,
		busy: doc.querySelector(LOADING) !== null,
		message: doc.querySelector(MESSAGE)?.textContent ?? '',
	});

	function watch(field) {
		win.clearInterval(timer);
		const started = Date.now();
		let previous = null;
		timer = win.setInterval(() => {
			const now = Date.now();
			if (now - started > GIVE_UP_MS || !field.isConnected) {
				win.clearInterval(timer);
				return;
			}
			const sample = look(field);
			const done = searchSettled({ now, lastInputAt, sample, previous });
			previous = sample;
			if (!done) return;
			win.clearInterval(timer);
			const body = searchPayload({ query: sample.value, results: sample.results, lang });
			if (body === null || !shouldReport(reported, body.query)) return;
			reported.push(body.query);
			void send('search', body);
		}, POLL_MS);
	}

	// The field is made when the search is first opened, so the listener is on the document.
	doc.addEventListener(
		'input',
		(event) => {
			const field = event.target;
			if (!(field instanceof win.HTMLInputElement) || !field.matches(FIELD)) return;
			lastInputAt = Date.now();
			watch(field);
		},
		true,
	);
}
