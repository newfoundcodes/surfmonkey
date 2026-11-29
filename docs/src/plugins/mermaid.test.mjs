import assert from 'node:assert/strict';
import test from 'node:test';
import { mermaidPlugin } from './mermaid.mjs';

const render = (node) => mermaidPlugin.code({ lang: 'mermaid', meta: '', value: 'graph TD\n  A --> B', ...node });

test('only mermaid fences are taken over', () => {
	assert.equal(mermaidPlugin.code({ lang: 'sh', meta: '', value: 'ls' }), undefined);
	assert.equal(mermaidPlugin.code({ lang: null, meta: '', value: 'ls' }), undefined);
});

test('the diagram stays in the page as text, escaped', () => {
	const { raw, mdxExpressions } = render({ value: 'graph TD\n  A["<b>x</b> & y"] --> B' });
	assert.equal(mdxExpressions, false);
	assert.ok(raw.includes('<pre class="mermaid">graph TD\n  A["&lt;b&gt;x&lt;/b&gt; &amp; y"] --&gt; B</pre>'));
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
