// The whole user path in the browser: a developer proposes a change through the form, and a DBA
// changes a lock budget, which makes an existing proof stale.
import { test } from '@e2e-dev/web';
import { expect } from 'e2e';
import { rehearsedChange, seed } from '../lib/api.ts';

const s = seed();
const unique = () => `${Date.now().toString(36)}${Math.floor(Math.random() * 1e4)}`;

test('a developer creates a change through the form and it shows up in the queue', { session: 'developer' }, async ({ app, screen, browser }) => {
  const title = `Index customer_id via form ${unique()}`;
  await app.open(`/console/projects/${s.projects.a}`);
  await expect(screen.getByRole('heading', { level: 1, name: 'orders' })).toBeVisible();
  await screen.getByRole('link', 'New change request').tap();
  await expect(screen.getByRole('heading', { level: 1, name: 'New change request' })).toBeVisible();
  await screen.getByLabel('Title').fill(title);
  await screen
    .getByLabel('Forward migration (SQL)')
    .fill('-- e2e:verdict=green\nCREATE INDEX customer_interactions_customer_idx ON public.customer_interactions (customer_id);');
  await expect(screen.getByText('Runs in a transaction')).toBeVisible();
  await screen.getByRole('button', 'Create and lint').tap();

  await expect(screen.getByRole('heading', { level: 2, name: 'Lint findings' })).toBeVisible();
  await expect(screen.getByText('CREATE INDEX without CONCURRENTLY blocks writes', { exact: false })).toBeVisible();
  await screen.getByRole('button', 'Rehearse on a clone').tap();

  await expect(screen.getByLabel('Verdict: Green: evidence holds').first()).toBeVisible();
  await expect(screen.getByRole('heading', { level: 1, name: new RegExp(`^CR-\\d+ ${title}$`) })).toBeVisible();
  await expect(browser).toHaveURL(/\/console\/changes\/CR-\d+$/);

  await app.open('/console/changes');
  await expect(screen.getByRole('link', { name: new RegExp(`${title}$`) })).toBeVisible();
});

test('a developer cannot add connections or set budgets and sees why', { session: 'developer' }, async ({ app, screen }) => {
  await app.open(`/console/projects/${s.projects.a}`);
  await expect(screen.getByRole('table', { name: 'Connections (DSN masked)' })).toBeVisible();
  await expect(screen.getByText('postgres://app:***@staging.invalid/orders')).toBeVisible();
  await expect(screen.getByText('not-a-real-password', { exact: false })).toHaveCount(0);
  await expect(screen.getByRole('button', 'Add connection')).toHaveAttribute('aria-disabled', 'true');
  await expect(screen.getByText('Only a DBA of this team can add or change connections.')).toBeVisible();
  await expect(screen.getByRole('button', 'Set budget')).toHaveAttribute('aria-disabled', 'true');
  await expect(screen.getByText('Only a DBA of this team can set lock budgets.')).toBeVisible();
});

test('a DBA changes a lock budget and the existing proof becomes stale', { session: 'dba' }, async ({ app, screen }) => {
  const id = await rehearsedChange(s.users.developer, s.projects.a2, `Ledger index ${unique()}`, 'green');
  await app.open(`/console/changes/${id}`);
  await expect(screen.getByText('Rehearsed: green', { exact: true }).first()).toBeVisible();

  await app.open(`/console/projects/${s.projects.a2}`);
  await expect(screen.getByRole('heading', { level: 1, name: 'ledger' })).toBeVisible();
  await screen.getByLabel('Invariant').selectOption('write_stall_budget');
  await screen.getByLabel('Table').fill('public.customer_interactions');
  await screen.getByLabel('Budget (ms)').fill(String(300 + Math.floor(Math.random() * 500)));
  await screen.getByRole('button', 'Set budget').tap();
  await expect(screen.getByRole('status')).toContainText('Budget saved. Proofs of this project are now stale.');

  await app.open(`/console/changes/${id}`);
  await expect(screen.getByRole('note')).toContainText('This proof is stale');
  await expect(screen.getByRole('button', 'Approve')).toHaveAttribute('aria-disabled', 'true');
  await expect(screen.getByRole('button', 'Lint')).toHaveAttribute('aria-disabled', 'false');
});
