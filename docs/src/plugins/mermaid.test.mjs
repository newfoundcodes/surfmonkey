import assert from 'node:assert/strict';
import test from 'node:test';
import { select } from 'hast-util-select';
import { toString } from 'hast-util-to-string';
import rehypeParse from 'rehype-parse';
import { markdownToHtml } from 'satteri';
import { unified } from 'unified';
import { mermaidPlugin } from './mermaid.mjs';

const render = (node) => mermaidPlugin.code({ lang: 'mermaid', meta: '', value: 'graph TD\n  A --> B', ...node });

test('only mermaid fences are taken over', () => {
	assert.equal(mermaidPlugin.code({ lang: 'sh', meta: '', value: 'ls' }), undefined);
	assert.equal(mermaidPlugin.code({ lang: null, meta: '', value: 'ls' }), undefined);
});

test('the diagram stays in the page as text, escaped', () => {
	const { raw, mdxExpressions } = render({ value: 'graph TD\n  A["<b>x</b> & y"] --> B' });
	assert.equal(mdxExpressions, false);
	assert.ok(raw.includes('<pre class="mermaid">graph TD&#10;  A["&lt;b&gt;x&lt;/b&gt; &amp; y"] --&gt; B</pre>'));
});

test('the figure is not an image, because the button that expands it sits inside it', () => {
	const { raw } = render({});
	assert.ok(raw.startsWith('<figure class="sm-mermaid not-content">'));
	assert.ok(!/role=/.test(raw), raw);
	assert.ok(!/aria-label/.test(raw), raw);
});

test('a title is the caption that names the figure, escaped', () => {
	const { raw } = render({ meta: 'title="A & B <c>"' });
	assert.ok(raw.includes('<figcaption class="sm-mermaid-caption">A &amp; B &lt;c&gt;</figcaption></figure>'));
	assert.ok(!render({}).raw.includes('figcaption'));
});

/** The page that the real pipeline makes of `markdown`, with the plugin in it. */
const page = (markdown) => markdownToHtml(markdown, { mdastPlugins: [mermaidPlugin] }).html;
const parse = (html) => unified().use(rehypeParse, { fragment: true }).parse(html);

test('the figure is one line, so that no blank line of the diagram can end the HTML block that it is', () => {
	const { raw } = render({ value: 'sequenceDiagram\n  A->>B: x\n\n  B->>A: y\r\n\r\n  A->>B: z' });
	assert.ok(!/[\r\n]/.test(raw), JSON.stringify(raw));
});

test('a diagram with a blank line in it stays one diagram when the Markdown is made into a page', () => {
	const source = 'sequenceDiagram\n    A->>B: x\n\n    B->>A: y';
	const html = page(`Before.\n\n\`\`\`mermaid\n${source}\n\`\`\`\n\nAfter.\n`);
	const tree = parse(html);
	const pre = select('figure.sm-mermaid > pre.mermaid', tree);
	assert.ok(pre, html);
	assert.equal(toString(pre), source, 'the browser gets the diagram as it was written, blank line and all');
	assert.equal(html.match(/<pre/g).length, 1, 'and nothing of it is left over as a code block');
	assert.equal(select('figure.sm-mermaid', tree).children.length, 1, 'the figure is closed after the diagram');
	assert.match(html, /<p>After\.<\/p>/);
});

test('a diagram that has none is the same through the pipeline as it always was, text and all', () => {
	const source = 'graph TD\n  A["<b>x</b> & y"] --> B';
	const html = page(`\`\`\`mermaid title="Flow & <more>"\n${source}\n\`\`\`\n`);
	const tree = parse(html);
	assert.equal(toString(select('pre.mermaid', tree)), source);
	assert.equal(toString(select('figcaption.sm-mermaid-caption', tree)), 'Flow & <more>');
});
