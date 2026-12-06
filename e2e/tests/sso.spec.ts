import { test, expect, type Page } from '@playwright/test';
import { mailbox, ssoDecks, ssoServer } from '../global-setup';

let deck = 1;

test.beforeEach(({}, info) => {
  deck = ssoDecks[info.project.name] ?? 1;
});

// The tests change the sharing of one deck per browser: run them in order.
test.describe.configure({ mode: 'serial' });

/** Signs in through the fake provider (the login_hint picks the account). */
async function signIn(page: Page, email: string, next: string) {
  await page.goto(`${ssoServer}/auth/login?login_hint=${encodeURIComponent(email)}&next=${encodeURIComponent(next)}`);
}

test('a deck needs sign-in and brings you back to it', async ({ page }) => {
  await page.goto(`${ssoServer}/d/${deck}`);
  // The fake provider signs in its default user (alice) without asking.
  await expect(page).toHaveURL(new RegExp(`:8797/d/${deck}(#.*)?$`));
  await expect(page.frameLocator('#prv-deck').locator('body')).toHaveAttribute('data-pt-ready', 'true');
});

test('the owner sees who is signed in and shares the deck', async ({ page }) => {
  await signIn(page, 'alice@example.com', `/d/${deck}`);
  await page.keyboard.press('c');
  await expect(page.locator('[data-prv="who"]')).toContainText('alice@example.com');
  await expect(page.locator('[data-prv="who"] .prv-tag')).toHaveText('owner');
  await expect(page.locator('.prv-name')).toHaveCount(0);
  await page.locator('[data-prv="share"]').click();
  await page.locator('[data-prv="share-email"]').fill('bob@example.com');
  await page.locator('[data-prv="share-add"]').click();
  await expect(page.locator('[data-member="bob@example.com"] select')).toHaveValue('commenter');
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');
  // Everyone signed in can be a commenter at most; the editor role goes to named people.
  await expect(page.locator('[data-prv="link-access"] option[value="editor"]')).toHaveCount(0);
  await expect(page.locator('[data-member="bob@example.com"] option[value="editor"]')).toHaveCount(1);
  // Chat notifications can be turned off for a confidential deck, and back on.
  const channels = page.locator('[data-prv="share-channels"]');
  await expect(channels).toBeChecked();
  await channels.uncheck();
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');
  await expect(page.locator('[data-prv="share-channels"]')).not.toBeChecked();
  await page.locator('[data-prv="share-channels"]').check();
  await expect(page.locator('[data-prv="share-channels"]')).toBeChecked();
});

test('a commenter comments under their own name', async ({ page }) => {
  await signIn(page, 'bob@example.com', `/d/${deck}#/2`);
  await expect(page.frameLocator('#prv-deck').locator('body')).toHaveAttribute('data-pt-ready', 'true');
  await page.keyboard.press('c');
  await expect(page.locator('[data-prv="who"] .prv-tag')).toHaveText('commenter');
  await expect(page.locator('[data-prv="share"]')).toHaveCount(0);
  await page.frameLocator('#prv-deck').locator('.pt-slide.is-active [data-sid]').first().click();
  await page.locator('.prv-pop textarea').fill('Bob was here');
  await page.locator('[data-prv="submit-comment"]').click();
  const card = page.locator('.prv-thread', { hasText: 'Bob was here' });
  await expect(card.locator('.prv-msg b').first()).toHaveText('Bob');
});

test('the owner gets an email about the new comment', async ({ request }) => {
  // The server gathers events for a second, then sends one email per person.
  const deckURL = `${ssoServer}/d/${deck}#/`;
  await expect
    .poll(async () => {
      const messages: { to: string[]; data: string }[] = await (await request.get(`${mailbox}/`)).json();
      return messages.filter((m) => m.to.includes('alice@example.com') && m.data.replace(/=\r\n/g, '').includes(deckURL)).map((m) => m.data);
    }, { timeout: 15_000 })
    .toEqual([expect.stringContaining('Bob was here')]);
  // Bob wrote it: he is not told about his own comment.
  const all: { to: string[]; data: string }[] = await (await request.get(`${mailbox}/`)).json();
  expect(all.filter((m) => m.to.includes('bob@example.com') && m.data.replace(/=\r\n/g, '').includes(deckURL))).toHaveLength(0);
});

test('someone without access does not see the deck', async ({ page }) => {
  await signIn(page, 'carol@example.com', '/');
  await expect(page.locator('[data-me]')).toHaveText('carol@example.com');
  await expect(page.locator(`tr[data-deck="${deck}"]`)).toHaveCount(0);
  const res = await page.request.get(`${ssoServer}/api/decks/${deck}`);
  expect(res.status()).toBe(404);
});

test('an account outside the allowed domains is refused', async ({ page }) => {
  await signIn(page, 'mallory@evil.test', '/');
  await expect(page.locator('h1')).toHaveText('Sign-in refused');
});

test('everyone signed in can view once link access is on', async ({ page, browser }) => {
  await signIn(page, 'alice@example.com', `/d/${deck}`);
  await page.keyboard.press('c');
  await page.locator('[data-prv="share"]').click();
  await page.locator('[data-prv="link-access"]').selectOption('viewer');
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');

  const carol = await browser.newPage();
  await signIn(carol, 'carol@example.com', `/d/${deck}#/2`);
  await expect(carol.frameLocator('#prv-deck').locator('body')).toHaveAttribute('data-pt-ready', 'true');
  await carol.keyboard.press('c');
  await expect(carol.locator('[data-prv="who"] .prv-tag')).toHaveText('viewer');
  // Viewers read the threads but cannot answer them.
  await carol.locator('[data-prv="scope"]').click();
  await expect(carol.locator('.prv-thread', { hasText: 'Bob was here' })).toBeVisible();
  await expect(carol.locator('[data-prv="reply"]')).toHaveCount(0);
  await carol.close();
});

test('signing out ends the session for every copy of the cookie', async ({ page, browser }) => {
  await signIn(page, 'bob@example.com', '/');
  await expect(page.locator('[data-me]')).toHaveText('bob@example.com');
  const copy = (await page.context().cookies()).filter((c) => c.name === 'peitho_session');
  expect(copy).toHaveLength(1);
  await page.getByRole('button', { name: 'Sign out' }).click();
  // Someone who kept the cookie is not signed in any more.
  const other = await browser.newContext();
  await other.addCookies(copy);
  const res = await other.request.get(`${ssoServer}/api/decks`);
  expect(res.status()).toBe(401);
  await other.close();
});

test('the owner marks a deck confidential', async ({ page }) => {
  await signIn(page, 'alice@example.com', `/d/${deck}`);
  await page.keyboard.press('c');
  await page.locator('[data-prv="share"]').click();
  await page.locator('[data-prv="share-confidential"]').check();
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');
  // Named people only, and never in chat channels.
  await expect(page.locator('[data-prv="link-access"]')).toBeDisabled();
  await expect(page.locator('[data-prv="link-access"]')).toHaveValue('');
  await expect(page.locator('[data-prv="share-channels"]')).not.toBeChecked();
  await page.reload();
  await expect(page.locator('[data-prv="confidential"]')).toHaveText('Confidential');
  // Back to normal for the other tests.
  await page.keyboard.press('c');
  await page.locator('[data-prv="share"]').click();
  await page.locator('[data-prv="share-confidential"]').uncheck();
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');
  await page.locator('[data-prv="share-channels"]').check();
  await expect(page.locator('[data-prv="share-status"]')).toHaveText('Saved.');
});
