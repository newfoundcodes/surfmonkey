const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/**
 * Sätteri mdast plugin that turns ```mermaid fenced code blocks into a
 * `<pre class="mermaid">` element wrapped in a styled figure. The diagram
 * source stays in the HTML as text, which keeps it readable for crawlers and
 * lets the Markdown mirror of the page round-trip it as a code block.
 * Rendering happens on the client only when a diagram is present (see
 * MarkdownContent.astro).
 *
 * The figure is not given role="img": the button that opens the diagram at
 * full size lives inside it, and a control may not sit inside an image. The
 * drawn diagram is an SVG with the text of its nodes, which a screen reader
 * can read, and a title (title="..." after the fence) is the figcaption that
 * names the figure.
 */
export const mermaidPlugin = {
	name: 'surfmonkey-mermaid',
	code(node) {
		if (node.lang !== 'mermaid') return;
		const title = (node.meta || '').match(/title="([^"]*)"/)?.[1];
		const html = [
			'<figure class="sm-mermaid not-content">',
			`<pre class="mermaid">${escape(node.value)}</pre>`,
			title ? `<figcaption class="sm-mermaid-caption">${escape(title)}</figcaption>` : '',
			'</figure>',
		].join('');
		return { raw: html, mdxExpressions: false };
	},
};
