// Accessibility scan of the change page (green and red proofs, and the open
// confirmation): no serious or critical axe violations.
import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { rehearsedChange, seed } from '../lib/api.ts';

const s = seed();

async function blockingViolations(page: import('@playwright/test').Page) {
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  expect(results.passes.length).toBeGreaterThan(10);
  return results.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id} (${v.impact}): ${v.nodes.length} nodes`);
}

test('project page (connections, budgets, changes) has no serious or critical violations', async ({ page }) => {
  await page.goto(`/console/projects/${s.projects.a}`);
  await expect(page.getByRole('table', { name: 'Connections (DSN masked)' })).toBeVisible();
  await expect(page.getByRole('table', { name: 'Lock budgets' })).toBeVisible();
  expect(await blockingViolations(page)).toEqual([]);
});

test('new change request form has no serious or critical violations', async ({ page }) => {
  await page.goto(`/console/projects/${s.projects.a}/changes/new`);
  await expect(page.getByRole('heading', { level: 1, name: 'New change request' })).toBeVisible();
  expect(await blockingViolations(page)).toEqual([]);
});

for (const verdict of ['green', 'red'] as const) {
  test(`change page with a ${verdict} proof has no serious or critical violations`, async ({ page }) => {
    const id = await rehearsedChange(s.users.developer, s.projects.a, `a11y ${verdict}`, verdict);
    await page.goto(`/console/changes/${id}`);
    await expect(page.getByRole('heading', { level: 1, name: `${id} a11y ${verdict}` })).toBeVisible();
    if (verdict === 'green') {
      await page.getByRole('button', { name: 'Approve', exact: true }).click(); // scan the confirmation too
      await expect(page.getByLabel(`Type ${id} to confirm`)).toBeVisible();
    }
    const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
    expect(results.passes.length).toBeGreaterThan(10); // the scan really evaluated the page
    const blocking = results.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
    expect(blocking.map((v) => `${v.id} (${v.impact}): ${v.nodes.length} nodes`)).toEqual([]);
  });
}
