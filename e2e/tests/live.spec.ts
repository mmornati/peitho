import { test, expect, type Browser, type Page } from '@playwright/test';
import { liveDecks, reviewServer } from '../global-setup';

let deck = 7;

test.beforeEach(({}, info) => {
  deck = liveDecks[info.project.name] ?? 7;
});

test.describe.configure({ mode: 'serial' });

/** Opens the deck in a fresh browser context, as a named reviewer. */
async function reviewer(browser: Browser, name: string, hash: string): Promise<Page> {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 720 } });
  // The deck frame has an opaque origin, without storage: only the review page keeps the name.
  await ctx.addInitScript((n) => { try { localStorage.setItem('peitho.reviewer', n); } catch { /* sandboxed frame */ } }, name);
  const page = await ctx.newPage();
  await page.goto(`${reviewServer}/d/${deck}${hash}`);
  await expect(page.frameLocator('#prv-deck').locator('body')).toHaveAttribute('data-pt-ready', 'true');
  return page;
}

/** Leaves the deck like closing the tab does (pagehide), then closes the browser context. */
async function leave(page: Page) {
  await page.goto('about:blank');
  await page.context().close();
}

test('reviewers see each other and where they are', async ({ browser }) => {
  const ann = await reviewer(browser, 'Ann Lee', '#/2');
  const bob = await reviewer(browser, 'Bob', '#/3');
  // Ann sees Bob, on another slide; she follows him with a click.
  const bobChip = ann.locator('[data-prv="people"] .prv-person', { hasText: 'B' });
  await expect(bobChip).toHaveCount(1);
  await expect(bobChip).toHaveAttribute('title', 'Bob · slide 3');
  await expect(bobChip).not.toHaveClass(/is-here/);
  await bobChip.click();
  await expect(ann.frameLocator('#prv-deck').locator('.pt-counter')).toHaveText('3 / 8');
  await expect(bobChip).toHaveClass(/is-here/);
  // Bob sees Ann move to his slide.
  await expect(bob.locator('[data-prv="people"] .prv-person', { hasText: 'AL' })).toHaveAttribute('title', 'Ann Lee · slide 3');
  // Bob leaves the deck: Ann sees it at once.
  await leave(bob);
  await expect(ann.locator('[data-prv="people"] .prv-person')).toHaveCount(0);
  await leave(ann);
});

test('a comment shows up for the others without reloading', async ({ browser }) => {
  const ann = await reviewer(browser, 'Ann Lee', '#/2');
  const bob = await reviewer(browser, 'Bob', '#/2');
  await ann.keyboard.press('c');
  await expect(ann.locator('[data-prv="people"] .prv-person')).toHaveCount(1);

  await bob.keyboard.press('c');
  await bob.frameLocator('#prv-deck').locator('.pt-slide.is-active [data-sid]').first().click();
  await bob.locator('.prv-pop textarea').fill('Live from Bob');
  await bob.locator('[data-prv="submit-comment"]').click();

  // Faster than the 4 s polling: it came through the live stream.
  await expect(ann.locator('.prv-thread', { hasText: 'Live from Bob' })).toBeVisible({ timeout: 2500 });
  await expect(ann.locator('[data-prv="toast"]')).toHaveText('Bob commented on slide 2');
  await expect(bob.locator('[data-prv="toast"]')).toBeHidden();
  await leave(ann);
  await leave(bob);
});

test('a new version is announced to the people on the deck', async ({ browser, request }) => {
  const ann = await reviewer(browser, 'Ann Lee', '#/1');
  const src = await request.get(`${reviewServer}/api/decks/${deck}/source`);
  expect(src.ok()).toBeTruthy();
  const res = await request.post(`${reviewServer}/api/decks/${deck}/versions`, {
    multipart: { source: { name: 'source.zip', mimeType: 'application/zip', buffer: await src.body() }, author: 'Claude', message: 'Live' },
  });
  expect(res.ok()).toBeTruthy();
  const v = (await res.json()).version;
  await expect(ann.locator('[data-prv="toast"]')).toContainText(`Claude published version ${v}`, { timeout: 2500 });
  await ann.locator('[data-prv="toast-link"]').click();
  await expect(ann.locator('.prv-version')).toHaveText(`v${v}`);
  await leave(ann);
});
