import assert from 'node:assert/strict';
import test from 'node:test';
import { absolutizeLinks, createHtmlToMarkdown, withoutPlayground } from './markdown-mirror.mjs';

// The converter takes whatever the docs build renders, so it is held to what must be true of any page and not to the
// output for the pages there are today: nothing the page says is lost, nothing it hides shows, and the links come out
// where they point. The pages are made at random from a seed, so a failure is replayed with the same one.

/** A small seeded generator (mulberry32): the same seed makes the same pages. */
function random(seed) {
	let a = seed >>> 0;
	const next = () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = a;
		t = Math.imul(t ^ (t >>> 15), t | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
	return { int: (n) => Math.floor(next() * n), pick: (list) => list[Math.floor(next() * list.length)], chance: (p) => next() < p };
}

const SEEDS = Array.from({ length: 300 }, (_, i) => i + 1);
const toAbsolute = (url) => `https://docs.example.com/base${url}`;

test('links: the root-relative ones are made absolute and nothing else is touched', () => {
	for (const seed of SEEDS) {
		const rnd = random(seed);
		let input = '';
		let expected = '';
		for (let i = 0, n = 1 + rnd.int(12); i < n; i++) {
			const word = `w${rnd.int(1000)}`;
			const path = `/${rnd.pick(['a', 'guides/x', 'api/v1/pages', 'x.png'])}${rnd.pick(['', '/', '#frag', '?q=1'])}`;
			const [piece, wanted] = rnd.pick([
				[`[${word}](${path})`, `[${word}](${toAbsolute(path)})`],
				[`<a href="${path}">${word}</a>`, `<a href="${toAbsolute(path)}">${word}</a>`],
				[`<img src='${path}' alt="${word}">`, `<img src='${toAbsolute(path)}' alt="${word}">`],
				[`[${word}](//cdn.example.com${path})`, null],
				[`[${word}](https://other.example${path})`, null],
				[`<a href="https://other.example${path}">${word}</a>`, null],
				[`<a href="//cdn.example.com${path}">${word}</a>`, null],
				[`[${word}](#frag)`, null],
				[`[${word}](../up/x)`, null],
				[`[${word}](mailto:a@example.com)`, null],
				[`plain ${word} text, with (parentheses), [brackets] and a / slash`, null],
			]);
			const separator = rnd.pick([' ', '\n', '\n\n']);
			input += piece + separator;
			expected += (wanted ?? piece) + separator;
		}
		const got = absolutizeLinks(input, toAbsolute);
		assert.equal(got, expected, `seed ${seed}`);
		assert.equal(absolutizeLinks(got, toAbsolute), got, `seed ${seed}: rewriting what was rewritten changed it`);
	}
});

/** What the rewriting was before it was made to take one pass: the model that the one pass is held to. */
function reference(markdown, toAbsolute) {
	const abs = (url) => (url.startsWith('//') ? url : toAbsolute(url));
	return markdown
		.replace(/\]\((\/[^)\s]*)\)/g, (_, url) => `](${abs(url)})`)
		.replace(/\b(href|src)=(["'])(\/[^"']*)\2/g, (_, attr, quote, url) => `${attr}=${quote}${abs(url)}${quote}`);
}

test('links: text that is nothing like a link is rewritten as the expression that defines it rewrites it, and quickly', () => {
	const alphabet = ['](', '](/', '[', ']', '(', ')', '/', '//', '"', "'", '=', 'href', 'src', ' ', '\n', '\u00a0', '\u2028', 'a', '\u00e9', '\ud83d\ude00', '<', '>', '\\'];
	for (const seed of SEEDS.concat(Array.from({ length: 1700 }, (_, i) => i + 1000))) {
		const rnd = random(seed);
		let input = '';
		for (let i = 0, n = rnd.int(80); i < n; i++) input += rnd.pick(alphabet);
		const got = absolutizeLinks(input, toAbsolute);
		assert.equal(got, reference(input, toAbsolute), `seed ${seed}: ${JSON.stringify(input)}`);
	}
	// A pattern that matches a long way and fails must not take a time that grows with the square of the page.
	const started = performance.now();
	for (const hostile of ['](/'.repeat(50000), 'href="/'.repeat(30000), "src='/".repeat(30000), '](' + '/'.repeat(100000), 'href="' + '/a'.repeat(50000)]) {
		absolutizeLinks(hostile, toAbsolute);
	}
	assert.ok(performance.now() - started < 5000, `took ${Math.round(performance.now() - started)} ms`);
});

test('playground placeholders: only they are removed, with the blank lines that follow them', () => {
	const placeholder = (rnd) => `<div class="sm-tryit" data-op="${rnd.pick(['screenshot', 'pdf', 'a b'])}"></div>`;
	for (const seed of SEEDS) {
		const rnd = random(seed);
		let input = '';
		let expected = '';
		let swallowing = false; // a placeholder takes the blank lines that follow it
		for (let i = 0, n = 1 + rnd.int(10); i < n; i++) {
			if (rnd.chance(0.3)) {
				input += placeholder(rnd) + '\n'.repeat(1 + rnd.int(3));
				swallowing = true;
				continue;
			}
			const line = rnd.pick([`text w${rnd.int(1000)}`, '## Heading', '```bash', 'curl -s http://x', '```', '', '<div class="other"></div>', '<div class="sm-tryit-not"></div> trailing', `  ${placeholder(rnd)}`]);
			input += line + '\n';
			if (line === '' && swallowing) continue;
			swallowing = false;
			expected += line + '\n';
		}
		assert.equal(withoutPlayground(input), expected, `seed ${seed}`);
		assert.equal(withoutPlayground(expected), expected, `seed ${seed}: removing what is gone changed the text`);
	}
});

// ---- pages ----

/** Words the page says (they must come out) and words it hides (they must not). */
function pageGenerator(rnd) {
	const kept = [];
	const hidden = [];
	let n = 0;
	const word = () => {
		const w = `kept${++n}`;
		kept.push(w);
		return w;
	};
	const secret = () => {
		const w = `hidden${++n}`;
		hidden.push(w);
		return w;
	};
	const inline = (depth) => {
		let html = '';
		for (let i = 0, count = 1 + rnd.int(4); i < count; i++) {
			html +=
				rnd.pick([
					() => word(),
					() => `<strong>${word()}</strong>`,
					() => `<em>${word()}</em>`,
					() => `<code>${word()}</code>`,
					() => `<a href="/guides/${word()}/">${word()}</a>`,
					() => `${word()}<br>${word()}`,
					() => `<span class="sr-only">${secret()}</span>${word()}`,
					() => (depth < 2 ? `<span>${inline(depth + 1)}</span>` : word()),
				])() + ' ';
		}
		return html;
	};
	const block = (depth) =>
		rnd.pick([
			() => `<p>${inline(0)}</p>`,
			() => {
				const level = 2 + rnd.int(3);
				return `<h${level} id="h${n}">${word()}<a class="sl-anchor-link" href="#h"><span class="sr-only">${secret()}</span></a></h${level}>`;
			},
			() => `<ul>${Array.from({ length: 1 + rnd.int(4) }, () => `<li>${inline(0)}${depth < 2 && rnd.chance(0.3) ? `<ul><li>${inline(0)}</li></ul>` : ''}</li>`).join('')}</ul>`,
			() => `<ol>${Array.from({ length: 1 + rnd.int(4) }, () => `<li>${inline(0)}</li>`).join('')}</ol>`,
			() => `<blockquote><p>${inline(0)}</p></blockquote>`,
			() => `<pre><code>${Array.from({ length: 1 + rnd.int(4) }, () => word()).join('\n')}</code></pre>`,
			() =>
				`<div class="expressive-code"><figure><figcaption>${secret()}</figcaption><pre data-language="${rnd.pick(['bash', 'json', 'go'])}"><code>${Array.from({ length: 1 + rnd.int(3) }, () => `<div class="ec-line">${word()}</div>`).join('')}</code></pre></figure></div>`,
			() => `<figure class="sm-mermaid"><pre class="mermaid">graph TD\n${word()}--&gt;${word()}</pre></figure>`,
			() => {
				const cols = 1 + rnd.int(4);
				const row = (tag) => `<tr>${Array.from({ length: cols }, () => `<${tag}>${inline(0)}</${tag}>`).join('')}</tr>`;
				return `<table><thead>${row('th')}</thead><tbody>${Array.from({ length: 1 + rnd.int(3) }, () => row('td')).join('')}</tbody></table>`;
			},
			() => `<div class="sm-page-tools"><button>${secret()}</button> ${secret()}</div>`,
			() => `<!-- ${secret()} -->`,
			() => `<script>var x = "${secret()}";</script>`,
			() => `<style>.a::after { content: "${secret()}" }</style>`,
			() => '<hr>',
			() => (depth < 3 ? `<div class="wrapper"><section>${Array.from({ length: 1 + rnd.int(3) }, () => block(depth + 1)).join('\n')}</section></div>` : `<p>${inline(0)}</p>`),
		])();
	const html = Array.from({ length: 1 + rnd.int(8) }, () => block(0)).join('\n');
	return { html, kept, hidden };
}

test('pages: everything a page says comes out, and nothing it hides does', async () => {
	const convert = createHtmlToMarkdown();
	for (const seed of SEEDS) {
		const { html, kept, hidden } = pageGenerator(random(seed));
		const markdown = await convert(html);
		for (const word of kept) assert.match(markdown, new RegExp(`\\b${word}\\b`), `seed ${seed}: ${word} is missing from\n${markdown}\n\nof\n${html}`);
		for (const word of hidden) assert.doesNotMatch(markdown, new RegExp(`\\b${word}\\b`), `seed ${seed}: ${word} showed in\n${markdown}`);
		assert.doesNotMatch(markdown, /\[object Object\]|\bundefined\b|<script|<style|<!--|sl-anchor-link|sr-only/, `seed ${seed}:\n${markdown}`);
		assert.equal((markdown.match(/^ *```/gm) ?? []).length % 2, 0, `seed ${seed}: a code fence is left open in\n${markdown}`);
		assert.equal(await convert(html), markdown, `seed ${seed}: the same page came out differently the second time`);
	}
});

test('pages: code keeps its lines and says what language it is', async () => {
	const convert = createHtmlToMarkdown();
	const out = await convert(
		'<div class="expressive-code"><figure><figcaption>file.sh</figcaption><pre data-language="bash"><code><div class="ec-line">curl -s \\</div><div class="ec-line">  http://x?a=1&amp;b=2</div></code></pre></figure></div>' +
			'<figure class="sm-mermaid"><pre class="mermaid">graph TD\nA--&gt;B</pre></figure>',
	);
	assert.equal(out, '```bash\ncurl -s \\\n  http://x?a=1&b=2\n```\n\n```mermaid\ngraph TD\nA-->B\n```');
});

test('pages: a page of any depth and size comes out in good time', async () => {
	const convert = createHtmlToMarkdown();
	const started = performance.now();
	const deep = `${'<div><blockquote>'.repeat(150)}kept-deep${'</blockquote></div>'.repeat(150)}`;
	assert.match(await convert(deep), /kept-deep/);
	const wide = Array.from({ length: 3000 }, (_, i) => `<p>row ${i} <a href="/x/${i}/">link</a></p>`).join('');
	const out = await convert(wide);
	assert.match(out, /row 2999 \[link\]\(\/x\/2999\/\)/);
	assert.ok(performance.now() - started < 20000, `took ${Math.round(performance.now() - started)} ms`);
});

test('pages: broken markup is read the way a browser reads it, and never fails', async () => {
	const convert = createHtmlToMarkdown();
	for (const html of ['', ' ', '<', '<<>>', '<p>unclosed <b>bold', '</div></p>text', '<table><td>cell', '<ul><li>a<li>b', '<a href=>x</a>', '<pre><code>', '<script>', '<!--', '<!-- never closed', '<p>&amp;&lt;&gt;&nbsp;&#0;&#x110000;&bogus;</p>', '\u0000<p>nul</p>', '<svg><text>vector</text></svg>', '<math><mi>x</mi></math>', '<input value=x><textarea>t</textarea><select><option>o</option></select>', '<img>', '<a><a>nested</a></a>', '<h2></h2>', '<p></p><p></p>']) {
		const out = await convert(html);
		assert.equal(typeof out, 'string', JSON.stringify(html));
		assert.doesNotMatch(out, /undefined|\[object Object\]/, JSON.stringify(html));
	}
});
