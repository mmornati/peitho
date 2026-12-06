import { test, expect } from '@playwright/test';
import { ssoServer, ssoTrapDeck } from '../global-setup';

// A deck is HTML and JavaScript written by its editors. In the review page it
// runs in a sandboxed frame with an opaque origin: its scripts get neither
// the reader's session nor the review page, and reach nothing on the network.
test('a trapped deck cannot use the session of the person who reads it', async ({ page, request }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(`${ssoServer}/auth/login?login_hint=alice@example.com&next=${encodeURIComponent(`/d/${ssoTrapDeck}`)}`);
  const deck = page.frameLocator('#prv-deck');
  await expect(deck.locator('body')).toHaveAttribute('data-pt-ready', 'true');
  const trap = deck.locator('#trap');
  await expect(trap).not.toHaveAttribute('data-api', 'pending');
  await expect(trap).not.toHaveAttribute('data-write', 'pending');
  await expect(trap).toHaveAttribute('data-api', 'blocked');
  await expect(trap).toHaveAttribute('data-write', 'blocked');
  await expect(trap).toHaveAttribute('data-parent', 'blocked');
  expect(['empty', 'blocked']).toContain(await trap.getAttribute('data-cookie'));

  // The forged messages opened nothing in the review page.
  await expect(page.locator('.prv-pop')).toHaveCount(0);
  // Nothing was written in Alice's name.
  const cookies = await page.context().cookies();
  const session = cookies.find((c) => c.name === 'peitho_session');
  expect(session).toBeTruthy();
  const comments = await (await page.request.get(`${ssoServer}/api/decks/${ssoTrapDeck}/comments`)).json();
  expect(comments).toEqual([]);
  // The review page itself still works.
  await page.keyboard.press('c');
  await expect(page.locator('.prv-panel')).toBeVisible();
  expect(errors).toEqual([]);
});
