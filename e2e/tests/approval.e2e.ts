// The approval path in the browser: a developer's green change cannot be
// approved by the developer; a DBA approves it with the typed confirmation.
import { test } from '@e2e-dev/web';
import { expect } from 'e2e';
import { rehearsedChange, seed } from '../lib/api.ts';

const s = seed();

test('a developer sees approve disabled with the reason', { session: 'developer' }, async ({ app, screen }) => {
  const id = await rehearsedChange(s.users.developer, s.projects.a, 'Index customer_id (developer view)', 'green');
  await app.open(`/console/changes/${id}`);
  await expect(screen.getByRole('heading', { level: 1, name: `${id} Index customer_id (developer view)` })).toBeVisible();
  await expect(screen.getByLabel('Verdict: Green: evidence holds').first()).toBeVisible();
  const approve = screen.getByRole('button', 'Approve');
  await expect(approve).toHaveAttribute('aria-disabled', 'true');
  await expect(screen.getByText('Only a DBA of this team can approve or reject.').first()).toBeVisible();
});

test('a DBA approves a green change with the typed confirmation', { session: 'dba' }, async ({ app, screen }) => {
  const id = await rehearsedChange(s.users.developer, s.projects.a, 'Index customer_id (DBA approval)', 'green');
  await app.open(`/console/changes/${id}`);
  await expect(screen.getByRole('heading', { level: 1, name: `${id} Index customer_id (DBA approval)` })).toBeVisible();
  await screen.getByRole('button', 'Approve').tap();
  const confirm = screen.getByRole('button', 'Confirm approve');
  await expect(confirm).toBeDisabled(); // nothing typed yet
  await screen.getByLabel('Target environment').selectOption({ label: 'staging' });
  await screen.getByLabel(`Type ${id} to confirm`).fill(id);
  await expect(confirm).toBeEnabled();
  await confirm.tap();
  await expect(screen.getByRole('status')).toContainText('Decision recorded: approved.');
  await expect(screen.getByText('Approved', { exact: true }).first()).toBeVisible();
});

test('a DBA cannot approve a red proof', { session: 'dba' }, async ({ app, screen }) => {
  const id = await rehearsedChange(s.users.developer, s.projects.a, 'Plain index (red)', 'red');
  await app.open(`/console/changes/${id}`);
  await expect(screen.getByRole('button', 'Approve')).toHaveAttribute('aria-disabled', 'true');
  await expect(screen.getByText('The proof is red: approval is not possible.')).toBeVisible();
});
