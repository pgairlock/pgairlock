// Signs in once per role through the console's login page and saves the
// session; tests restore it with { session: 'developer' | 'dba' }.
import { test } from '@e2e-dev/web';
import { credentials, expect } from 'e2e';

for (const role of ['developer', 'dba'] as const) {
  test.setup(`sign in as ${role}`, { sessions: [role] }, async ({ app, screen, session, browser }) => {
    const user = credentials.user(role);
    await app.open('/console/login');
    await screen.getByLabel('Email').fill(user.username);
    await screen.getByLabel('Password').fill(user.password);
    await screen.getByRole('button', 'Sign in').tap();
    await expect(browser).toHaveURL('/console/changes');
    await expect(screen.getByRole('heading', { name: 'Change queue' })).toBeVisible();
    await session.save(role);
  });
}
