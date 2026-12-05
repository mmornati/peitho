import { test, expect } from '@playwright/test';
import { githubServer } from '../global-setup';

// The fake GitHub signs in the account named by the login parameter (from
// login_hint) without asking, like an already authorized OAuth App.

test('signs in with GitHub, known by the primary verified email', async ({ page }) => {
  await page.goto(`${githubServer}/auth/login?login_hint=dana@example.com&next=/`);
  await expect(page).toHaveURL(`${githubServer}/`);
  await expect(page.locator('[data-me]')).toHaveText('dana@example.com');
  const me = await page.request.get(`${githubServer}/auth/me`);
  expect(await me.json()).toMatchObject({ email: 'dana@example.com', name: 'Dana Octo' });
});

test('refuses a GitHub account outside the allowed emails', async ({ page }) => {
  await page.goto(`${githubServer}/auth/login?login_hint=mallory@other.org&next=/`);
  await expect(page.locator('body')).toContainText('mallory@other.org is not allowed on this server');
  expect((await page.request.get(`${githubServer}/auth/me`)).status()).toBe(401);
});

test('refuses a GitHub account without a verified email', async ({ page }) => {
  await page.goto(`${githubServer}/auth/login?login_hint=unverified@example.com&next=/`);
  await expect(page.locator('body')).toContainText('no verified primary email');
  expect((await page.request.get(`${githubServer}/auth/me`)).status()).toBe(401);
});
