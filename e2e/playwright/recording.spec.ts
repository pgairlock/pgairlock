// Records the approval flow (video, converted to a GIF in CI) for reviewers.
import { expect, test } from '@playwright/test';
import { rehearsedChange, seed } from '../lib/api.ts';

const s = seed();

test('approval flow recording', async ({ page }) => {
  const id = await rehearsedChange(s.users.developer, s.projects.a, 'Index customer_id (recorded)', 'green');
  await page.goto('/console/changes');
  await page.getByRole('link', { name: new RegExp(`${id} `) }).click();
  await expect(page.getByRole('heading', { level: 1, name: `${id} Index customer_id (recorded)` })).toBeVisible();
  await page.getByRole('button', { name: 'Approve', exact: true }).click();
  await page.getByLabel(`Type ${id} to confirm`).pressSequentially(id, { delay: 60 });
  await page.getByRole('button', { name: 'Confirm approve' }).click();
  await expect(page.getByRole('status')).toContainText('Decision recorded: approved.');
  await page.waitForTimeout(800); // let the recording show the result
});
