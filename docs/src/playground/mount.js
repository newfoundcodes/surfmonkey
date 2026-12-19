/**
 * Finds the "Try it" placeholders of the page (one per operation, written by
 * api-reference/endpoints.mjs) and gives each a button that opens its panel. The
 * playground data (public/playground.json) is fetched the first time a panel
 * opens, so a page nobody tries pays for nothing but this file.
 */
import { withBase } from '../site';
import { createPanel, h, loadData } from './panel.js';
import './playground.css';

for (const host of document.querySelectorAll('.sm-tryit[data-operation]')) {
	if (host.dataset.ready) continue;
	host.dataset.ready = 'true';
	const operationId = host.dataset.operation;
	const slot = h('div', { class: 'sm-tryit-slot', hidden: true });
	const toggle = h('button', { type: 'button', class: 'sm-tryit-toggle', 'aria-expanded': 'false' }, h('span', { class: 'sm-tryit-play', 'aria-hidden': 'true', text: '▶' }), 'Try it');
	let built = false;
	toggle.addEventListener('click', async () => {
		const open = slot.hidden;
		slot.hidden = !open;
		toggle.setAttribute('aria-expanded', String(open));
		toggle.classList.toggle('is-open', open);
		if (!open || built) return;
		built = true;
		slot.replaceChildren(h('p', { class: 'sm-pg-muted', text: 'Loading…' }));
		try {
			const data = await loadData(withBase('/playground.json'));
			const operation = data.operations[operationId];
			if (!operation) throw new Error(`the data has no operation ${operationId}`);
			slot.replaceChildren();
			createPanel(slot, operation, data);
		} catch (error) {
			built = false;
			slot.replaceChildren(h('p', { class: 'sm-pg-callout is-error', text: `The playground could not be loaded: ${error.message}` }));
		}
	});
	host.append(toggle, slot);
}
