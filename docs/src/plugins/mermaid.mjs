const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/**
 * The diagram as the text of an element, on one line. The figure goes into the Markdown as an HTML block, and an HTML
 * block ends at the first blank line, so a diagram that has one (the sequence diagram of "Request lifecycle" did) was cut
 * in two, with the rest of it set as a code block and the figure left open. A line feed written as a character
 * reference is a line feed to the browser and no line at all to the Markdown parser.
 */
const lines = (s) => escape(s).replace(/\r?\n/g, '&#10;');

/**
 * Sätteri mdast plugin that turns ```mermaid fenced code blocks into a
 * `<pre class="mermaid">` element wrapped in a styled figure. The diagram
 * source stays in the HTML as text, which keeps it readable for crawlers and
 * lets the Markdown mirror of the page round-trip it as a code block.
 * Rendering happens on the client only when a diagram is present (see
 * MarkdownContent.astro).
 *
 * The figure is one line of HTML (see `lines`). It is not given role="img": the button that opens the diagram at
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
			`<pre class="mermaid">${lines(node.value)}</pre>`,
			title ? `<figcaption class="sm-mermaid-caption">${escape(title)}</figcaption>` : '',
			'</figure>',
		].join('');
		return { raw: html, mdxExpressions: false };
	},
};
