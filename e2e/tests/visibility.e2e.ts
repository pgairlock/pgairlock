// Team scoping in the browser: another team's change is invisible (404 page,
// same as a missing id) and absent from the queue.
import { test } from '@e2e-dev/web';
import { expect } from 'e2e';
import { seed } from '../lib/api.ts';

const s = seed();

test("a developer gets the not-found page for another team's change", { session: 'developer' }, async ({ app, screen }) => {
  await app.open(`/console/changes/${s.foreign_change}`);
  await expect(screen.getByRole('heading', { level: 1, name: 'Change request not found' })).toBeVisible();
  await expect(screen.getByText('This change request does not exist or is not visible to you.')).toBeVisible();
  await expect(screen.getByText('Team B private change')).toHaveCount(0);
});

test('a missing change id looks the same', { session: 'developer' }, async ({ app, screen }) => {
  await app.open('/console/changes/CR-999999');
  await expect(screen.getByRole('heading', { level: 1, name: 'Change request not found' })).toBeVisible();
});

test("another team's change is not in the queue", { session: 'developer' }, async ({ app, screen }) => {
  await app.open('/console/changes');
  await expect(screen.getByRole('heading', { name: 'Change queue' })).toBeVisible();
  await expect(screen.getByText('Team B private change')).toHaveCount(0);
  // anchored: CR-1 must not match CR-10, CR-11, …
  await expect(screen.getByRole('link', { name: new RegExp(`^${s.foreign_change} `) })).toHaveCount(0);
  await expect(screen.getByRole('link', { name: /^CR-\d+ / }).first()).toBeVisible(); // the queue itself is not empty
});
