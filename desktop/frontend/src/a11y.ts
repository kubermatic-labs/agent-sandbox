import axe from 'axe-core';
import { expect } from 'vitest';

/**
 * Checks the page against WCAG 2.2 AA. jsdom has no layout and no colours, so
 * contrast is left to the kit's own tests.
 */
export async function expectAccessible() {
  const { violations } = await axe.run(document.body, {
    runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'],
    rules: { 'color-contrast': { enabled: false } },
  });
  expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html).join(' ')}`)).toEqual([]);
}
