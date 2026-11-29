/**
 * Sätteri hast plugin that names the checkboxes of Markdown task lists.
 *
 * `- [ ] item` becomes a disabled checkbox followed by the text of the item, and nothing ties the two together, so
 * a screen reader reads "check box, not checked" for each of them with no hint of what is, or is not, done. This
 * gives each checkbox the text of its own item as its name (the text of a list nested under the item is left out,
 * and a long item is cut at a word), so the roadmap and the checklists of the deployment pages say what they tick.
 */

/** The label of a task: its text on one line, cut at a word when it is longer than the limit. */
export function labelOf(text, limit = 140) {
	const one = text.replace(/\s+/g, ' ').trim();
	if (one.length <= limit) return one;
	const cut = one.slice(0, limit - 1);
	const at = cut.lastIndexOf(' ');
	return `${(at > limit / 2 ? cut.slice(0, at) : cut).replace(/[\s,;:.(–-]+$/, '')}…`;
}

const NESTED_LISTS = new Set(['ul', 'ol']);

export const taskListLabelsPlugin = {
	name: 'surfmonkey-task-list-labels',
	element: {
		filter: ['input'],
		visit(node, ctx) {
			if (node.properties?.type !== 'checkbox') return;
			if (node.properties['ariaLabel'] || node.properties['ariaLabelledBy']) return;
			const owner = ctx.parent(node);
			const text = (owner.children ?? [])
				.filter((child) => child !== node && !(child.type === 'element' && (NESTED_LISTS.has(child.tagName) || child.tagName === 'input')))
				.map((child) => ctx.textContent(child))
				.join('');
			const label = labelOf(text);
			if (label) ctx.setProperty(node, 'ariaLabel', label);
		},
	},
};
