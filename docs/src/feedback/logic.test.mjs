import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
	GIVE_UP_MS,
	MAX_COMMENT,
	MAX_QUERY,
	MAX_SEARCHES_PER_VIEW,
	POLL_MS,
	SETTLE_MS,
	feedbackEndpoint,
	looksPrivate,
	nextState,
	normalizeQuery,
	searchPayload,
	searchSettled,
	shouldReport,
	trackingRefused,
	votePayload,
} from './logic.js';

test('the endpoint is an https address, or one on this machine, without anything that is not a path', () => {
	assert.equal(feedbackEndpoint('https://feedback.example.com'), 'https://feedback.example.com');
	assert.equal(feedbackEndpoint('  https://feedback.example.com/  '), 'https://feedback.example.com');
	assert.equal(feedbackEndpoint('https://example.com/docs/feedback///'), 'https://example.com/docs/feedback');
	assert.equal(feedbackEndpoint('https://example.com:8443'), 'https://example.com:8443');
	assert.equal(feedbackEndpoint('http://127.0.0.1:8088'), 'http://127.0.0.1:8088');
	assert.equal(feedbackEndpoint('http://localhost:8088/'), 'http://localhost:8088');
	assert.equal(feedbackEndpoint('http://[::1]:8088'), 'http://[::1]:8088');
	for (const bad of [undefined, null, 42, '', '   ', 'feedback.example.com', 'http://feedback.example.com', 'ftp://example.com', 'https://user:pass@example.com', 'https://example.com?x=1', 'https://example.com#x', 'javascript:alert(1)', 'https://']) {
		assert.equal(feedbackEndpoint(bad), '', `${String(bad)} is not an endpoint`);
	}
});

test('a browser that says not to track is not sent to, whichever way it says it', () => {
	assert.equal(trackingRefused({}, {}), false);
	assert.equal(trackingRefused(), false);
	assert.equal(trackingRefused({ doNotTrack: '1' }), true);
	assert.equal(trackingRefused({ doNotTrack: 'yes' }), true);
	assert.equal(trackingRefused({ msDoNotTrack: '1' }), true);
	assert.equal(trackingRefused({}, { doNotTrack: '1' }), true);
	assert.equal(trackingRefused({ globalPrivacyControl: true }), true);
	// "0" and "unspecified" are readers who have not asked.
	assert.equal(trackingRefused({ doNotTrack: '0', msDoNotTrack: '0', globalPrivacyControl: false }, { doNotTrack: 'unspecified' }), false);
	assert.equal(trackingRefused({ doNotTrack: null, globalPrivacyControl: undefined }), false);
});

// The rules of the page and of the collector are the same ones. These lists are the ones of tools/docsfeedback/validate_test.go.
const PRIVATE = ['write to nathanne@nthnn.dev', 'my number is 0123456789', 'token abcdefghijklmnop0123456789', 'ghp_0123456789abcdefghijklmnopqrstuvwxyz', 'eyJhbGciOiJIUzI1NiJ9.e30 and some more words 4111111111111111'];
const PLAIN = [
	'the margins example does not say which unit it uses',
	'X-Surfmonkey-Wait-For-Selector has no example',
	'waitForSelector and waitForFunction',
	'status 429 on /api/v1/pdf after 5 requests',
	'chrome 153.0.8010.12',
	'set server.port to 9876 and restart',
	'the at sign @ alone and an @mention are not an address',
];

test('what looks private is the same as for the collector', () => {
	for (const text of PRIVATE) assert.equal(looksPrivate(text), true, text);
	for (const text of PLAIN) assert.equal(looksPrivate(text), false, text);
});

test('a search is sent as lower case words, and not when it is too short, too long, with a control character, or private', () => {
	assert.equal(normalizeQuery('  PDF   Margins '), 'pdf margins');
	assert.equal(normalizeQuery('waitUntil\tnetworkidle'), 'waituntil networkidle');
	assert.equal(normalizeQuery('márgenes del pdf'), 'márgenes del pdf');
	assert.equal(normalizeQuery('port 9876'), 'port 9876');
	for (const bad of [undefined, null, 7, '', ' ', 'a', 'x'.repeat(MAX_QUERY + 1), 'pdf\u0000margins', 'me@example.com', 'abcdefghijklmnop0123456789', '1234567']) {
		assert.equal(normalizeQuery(bad), null, `${String(bad)}`);
	}
	assert.equal(normalizeQuery('é'.repeat(MAX_QUERY)), 'é'.repeat(MAX_QUERY), 'the limit is in characters, not bytes');
	assert.equal(normalizeQuery('😀'.repeat(MAX_QUERY)), '😀'.repeat(MAX_QUERY), 'and a character is a character, not half of one');
});

test('a vote is the path of the page and a yes or no, with the language when there is one', () => {
	assert.deepEqual(votePayload({ page: '/guides/pdf/', helpful: true, lang: 'en' }), { page: '/guides/pdf/', helpful: true, lang: 'en' });
	assert.deepEqual(votePayload({ page: '/guides/pdf/?utm_source=x#margins', helpful: false }), { page: '/guides/pdf/', helpful: false });
	assert.deepEqual(votePayload({ page: '/', helpful: 'yes' }), { page: '/', helpful: false }, 'only true is a yes');
});

test('a comment goes with a no, trimmed, cut to the length the collector takes, and not when it is empty', () => {
	assert.equal(votePayload({ page: '/', helpful: false, comment: '  The example is wrong.  ' }).comment, 'The example is wrong.');
	assert.equal('comment' in votePayload({ page: '/', helpful: false, comment: '   ' }), false);
	assert.equal('comment' in votePayload({ page: '/', helpful: false }), false);
	assert.equal('comment' in votePayload({ page: '/', helpful: true, comment: 'a comment on a yes is not sent' }), false);
	assert.equal([...votePayload({ page: '/', helpful: false, comment: '😀'.repeat(MAX_COMMENT + 40) }).comment].length, MAX_COMMENT);
});

test('a search is sent with how many results it showed, from 0, as a whole number', () => {
	assert.deepEqual(searchPayload({ query: 'PDF margins', results: 0, lang: 'es' }), { query: 'pdf margins', results: 0, lang: 'es' });
	assert.deepEqual(searchPayload({ query: 'pdf', results: 4.9 }), { query: 'pdf', results: 4 });
	assert.deepEqual(searchPayload({ query: 'pdf', results: -3 }), { query: 'pdf', results: 0 });
	assert.deepEqual(searchPayload({ query: 'pdf', results: 1e9 }), { query: 'pdf', results: 10000 });
	assert.equal(searchPayload({ query: 'pdf', results: Number.NaN }), null);
	assert.equal(searchPayload({ query: 'me@example.com', results: 1 }), null);
});

test('a visit reports a few searches, and not the same one twice', () => {
	assert.equal(shouldReport([], 'pdf'), true);
	assert.equal(shouldReport(['pdf'], 'pdf'), false);
	assert.equal(shouldReport(['pdf'], 'pdf margins'), true);
	const full = Array.from({ length: MAX_SEARCHES_PER_VIEW }, (_, i) => `query ${i}`);
	assert.equal(shouldReport(full, 'another'), false);
});

test('a search has settled when the field was left alone, nothing loads, and two looks in a row agree', () => {
	const look = { value: 'pdf', results: 5, busy: false, message: '18 results for pdf' };
	const base = { now: 10_000, lastInputAt: 10_000 - SETTLE_MS, sample: look, previous: { ...look } };
	assert.equal(searchSettled(base), true);
	assert.equal(searchSettled({ ...base, lastInputAt: base.now - SETTLE_MS + 1 }), false, 'the reader is still typing');
	assert.equal(searchSettled({ ...base, previous: null }), false, 'one look is not two');
	assert.equal(searchSettled({ ...base, sample: { ...look, busy: true } }), false, 'results are loading');
	assert.equal(searchSettled({ ...base, previous: { ...look, busy: true } }), false);
	assert.equal(searchSettled({ ...base, previous: { ...look, results: 0 } }), false, 'the results changed between the looks');
	assert.equal(searchSettled({ ...base, previous: { ...look, value: 'pd' } }), false, 'the words changed between the looks');
	assert.equal(searchSettled({ ...base, previous: { ...look, message: 'Searching for pdf' } }), false, 'the message changed between the looks');
	assert.equal(searchSettled({ ...base, sample: { value: 'pdf', results: 0, busy: false }, previous: { value: 'pdf', results: 0, busy: false } }), true, 'no results is a result');
	assert.ok(POLL_MS < SETTLE_MS && SETTLE_MS < GIVE_UP_MS, 'a search is looked at several times before it is given up on');
});

test('the buttons: a yes is sent at once, a no waits for the comment, and a vote is not sent twice', () => {
	assert.equal(nextState('ask', 'yes'), 'sending');
	assert.equal(nextState('ask', 'no'), 'comment');
	assert.equal(nextState('comment', 'send'), 'sending');
	assert.equal(nextState('comment', 'skip'), 'sending');
	assert.equal(nextState('comment', 'leave'), 'closed', 'a reader who leaves with a no typed in it has voted');
	assert.equal(nextState('sending', 'sent'), 'thanks');
	assert.equal(nextState('sending', 'failed'), 'failed');
	assert.equal(nextState('failed', 'retry'), 'sending');
	// Nothing else does anything: a second click on a yes is not a second vote.
	assert.equal(nextState('sending', 'yes'), 'sending');
	assert.equal(nextState('sending', 'no'), 'sending');
	assert.equal(nextState('thanks', 'yes'), 'thanks');
	assert.equal(nextState('thanks', 'send'), 'thanks');
	assert.equal(nextState('closed', 'leave'), 'closed', 'and a page that is hidden twice sends once');
	assert.equal(nextState('ask', 'leave'), 'ask', 'a reader who leaves without voting has not voted');
	assert.equal(nextState('nowhere', 'yes'), 'nowhere');
});
