import { test, expect } from '@playwright/test';
import { samlServer } from '../global-setup';

// The fake SAML identity provider signs in the login_hint account without
// asking, and posts its signed, encrypted answer back like a real one.

test('signs in with SAML and comes back to the page asked for', async ({ page }) => {
  await page.goto(`${samlServer}/auth/login?login_hint=carol@example.com&next=/`);
  await expect(page).toHaveURL(`${samlServer}/`);
  await expect(page.locator('[data-me]')).toHaveText('carol@example.com');
  const me = await page.request.get(`${samlServer}/auth/me`);
  expect(await me.json()).toMatchObject({ email: 'carol@example.com', name: 'Carol Example' });
});

test('a protected page sends you through SAML first', async ({ page }) => {
  await page.goto(`${samlServer}/d/1`);
  // Default user of the provider; the deck does not exist, but the sign-in went through.
  await expect(page).toHaveURL(new RegExp(':8794/d/1'));
  const me = await page.request.get(`${samlServer}/auth/me`);
  expect((await me.json()).email).toBe('alice@example.com');
});

test('refuses accounts outside the allowed domains', async ({ page }) => {
  await page.goto(`${samlServer}/auth/login?login_hint=mallory@other.org&next=/`);
  await expect(page.locator('body')).toContainText('mallory@other.org is not allowed on this server');
  const me = await page.request.get(`${samlServer}/auth/me`);
  expect(me.status()).toBe(401);
});

test('publishes its metadata for the identity provider', async ({ request }) => {
  const res = await request.get(`${samlServer}/auth/saml/metadata`);
  expect(res.ok()).toBeTruthy();
  const xml = await res.text();
  expect(xml).toContain(`entityID="${samlServer}/auth/saml/metadata"`);
  expect(xml).toContain(`Location="${samlServer}/auth/saml/acs"`);
});
