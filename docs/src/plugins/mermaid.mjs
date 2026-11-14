const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/**
 * Sätteri mdast plugin that turns ```mermaid fenced code blocks into a
 * `<pre class="mermaid">` element wrapped in a styled figure. The diagram
 * source stays in the HTML as text, which keeps it readable for crawlers and
 * lets the Markdown mirror of the page round-trip it as a code block.
 * Rendering happens on the client only when a diagram is present (see
 * MarkdownContent.astro).
 */
export const mermaidPlugin = {
	name: 'surfmonkey-mermaid',
	code(node) {
		if (node.lang !== 'mermaid') return;
		const title = (node.meta || '').match(/title="([^"]*)"/)?.[1];
		const html = [
			'<figure class="sm-mermaid not-content" role="img"',
			title ? ` aria-label="${escape(title)}"` : '',
			'>',
			`<pre class="mermaid">${escape(node.value)}</pre>`,
			title ? `<figcaption class="sm-mermaid-caption">${escape(title)}</figcaption>` : '',
			'</figure>',
		].join('');
		return { raw: html, mdxExpressions: false };
	},
};
