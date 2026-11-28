// Signs in through the console once per role and saves the storageState.
import { expect, test as setup } from '@playwright/test';

const password = process.env.E2E_PASSWORD ?? '';

for (const [role, email] of [['developer', 'dev@a.test'], ['dba', 'dba@a.test']] as const) {
  setup(`sign in as ${role}`, async ({ page }) => {
    await page.goto('/console/login');
    await page.getByLabel('Email').fill(email);
    await page.getByLabel('Password').fill(password);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page).toHaveURL(/\/console\/changes$/);
    await expect(page.getByRole('heading', { name: 'Change queue' })).toBeVisible();
    await page.context().storageState({ path: `.auth/${role}.json` });
  });
}
