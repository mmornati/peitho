import { test, expect, type Page } from '@playwright/test';
import { createHmac } from 'node:crypto';
import { reviewDecks, webhookSecret, webhookSink } from '../global-setup';

const server = 'http://127.0.0.1:8799';
let deck = 1;
let api = '';

test.beforeEach(({}, info) => {
  deck = reviewDecks[info.project.name] ?? 1;
  api = `${server}/api/decks/${deck}`;
});

// Review tests share the same published deck, so they run one after the other.
test.describe.configure({ mode: 'serial' });

async function openReview(page: Page, hash = '#/2') {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(`${server}/d/${deck}${hash}`);
  await expect(page.frameLocator('#prv-deck').locator('body')).toHaveAttribute('data-pt-ready', 'true');
  await expect(page.locator('.prv-toggle')).toBeVisible();
  return errors;
}

test('dashboard lists the published deck', async ({ page }) => {
  await page.goto(server + '/');
  await expect(page.locator(`tr[data-deck="${deck}"] a`)).toHaveText('Hello Peitho');
});

test('the review mode opens a side panel and keeps the deck usable', async ({ page }) => {
  const errors = await openReview(page);
  const before = await page.frameLocator('#prv-deck').locator('.pt-slide.is-active').boundingBox();
  await page.keyboard.press('c');
  await expect(page.locator('.prv-panel')).toBeVisible();
  const after = await page.frameLocator('#prv-deck').locator('.pt-slide.is-active').boundingBox();
  expect(after!.x + after!.width).toBeLessThanOrEqual(1280 - 360 + 1);
  expect(after!.width).toBeLessThan(before!.width + 1);
  await page.keyboard.press('ArrowRight');
  await expect(page.frameLocator('#prv-deck').locator('.pt-counter')).toHaveText('3 / 8');
  expect(errors).toEqual([]);
});

test('a reviewer comments on an element, replies and resolves', async ({ page, request }) => {
  await openReview(page);
  await page.keyboard.press('c');
  await page.locator('.prv-name').fill('Marco');
  await page.locator('.prv-name').dispatchEvent('change');

  await page.frameLocator('#prv-deck').locator('.pt-slide.is-active [data-sid="why.h1"]').click();
  const pop = page.locator('.prv-pop');
  await expect(pop).toBeVisible();
  await expect(pop.locator('.prv-sid')).toHaveText('why.h1');
  await pop.locator('textarea').fill('Title is too generic');
  // Typing must not move the deck.
  await expect(page.frameLocator('#prv-deck').locator('.pt-counter')).toHaveText('2 / 8');
  await pop.locator('[data-prv=submit-comment]').click();
  await expect(pop).toBeHidden();

  const thread = page.locator('.prv-thread').filter({ hasText: 'Title is too generic' });
  await expect(thread).toBeVisible();
  await expect(thread).toContainText('Marco');
  await expect(page.frameLocator('#prv-deck').locator('[data-sid="why.h1"]')).toHaveAttribute('data-prv-count', '1');
  await expect(page.locator('.prv-count')).toHaveText('1');

  const comments = await (await request.get(`${api}/comments`)).json();
  const c = comments.find((x: any) => x.body === 'Title is too generic');
  expect(c).toMatchObject({ slide: 'why', sid: 'why.h1', author: 'Marco', status: 'open', quote: 'Why Peitho?', version: 1 });

  await thread.locator('textarea').fill('Maybe "Why slides as code?"');
  await thread.locator('[data-prv=reply]').click();
  await expect(thread).toContainText('Why slides as code?');

  await thread.locator('[data-prv=resolve]').click();
  await expect(page.locator('.prv-thread.is-resolved').filter({ hasText: 'Title is too generic' })).toBeVisible();
  await expect(page.frameLocator('#prv-deck').locator('[data-sid="why.h1"]')).not.toHaveAttribute('data-prv-count', /.*/);
});

test('a reviewer edits text inline and it is recorded as a pending edit', async ({ page, request }) => {
  await openReview(page, '#/1');
  await page.keyboard.press('c');
  const target = page.frameLocator('#prv-deck').locator('.pt-slide.is-active [data-sid="cover.p1"]');
  await target.click();
  await page.locator('[data-prv=edit-text]').click();
  await expect(target).toHaveAttribute('contenteditable', 'true');
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.type('Slides as code for humans and agents');
  // Typing in the slide must not navigate.
  await expect(page.frameLocator('#prv-deck').locator('.pt-counter')).toHaveText('1 / 8');
  await page.locator('[data-prv=save-edit]').click();

  const edit = page.locator('.prv-edit').filter({ hasText: 'for humans and agents' });
  await expect(edit).toBeVisible();
  await expect(edit.locator('.prv-before')).toHaveText('Slides as code, made for coding agents');
  const edits = await (await request.get(`${api}/edits`)).json();
  expect(edits.at(-1)).toMatchObject({ slide: 'cover', sid: 'cover.p1', status: 'pending', after: 'Slides as code for humans and agents' });
});

test('agent replies made through the API show up without reloading', async ({ page, request }) => {
  await openReview(page, '#/4');
  await page.keyboard.press('c');
  const created = await (await request.post(`${api}/comments`, { data: { slide: 'compare', sid: 'compare.code1', body: 'Use a real example' } })).json();
  await expect(page.locator(`.prv-thread[data-comment="${created.id}"]`)).toBeVisible({ timeout: 10_000 });
  await request.post(`${api}/comments/${created.id}/replies`, { data: { body: 'Done in v2', author: 'Claude' } });
  await expect(page.locator(`.prv-thread[data-comment="${created.id}"]`)).toContainText('Done in v2', { timeout: 10_000 });
});

test('the "all slides" scope lists open comments of other slides and jumps to them', async ({ page, request }) => {
  await request.post(`${api}/comments`, { data: { slide: 'thanks', sid: 'thanks.h1', body: 'Add contact details' } });
  await openReview(page, '#/1');
  await page.keyboard.press('c');
  await page.locator('[data-prv=scope]').click();
  const thread = page.locator('.prv-thread').filter({ hasText: 'Add contact details' });
  await expect(thread).toBeVisible();
  await thread.locator('.prv-link').click();
  await expect(page.frameLocator('#prv-deck').locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'thanks');
});

test('the downloadable deck has no review widget', async ({ request }) => {
  const html = await (await request.get(`${server}/d/${deck}/raw`)).text();
  expect(html).not.toContain('PEITHO_REVIEW');
  expect(html).toContain('data-sid="why.h1"');
});

test('comments and replies reach the webhook, signed', async ({ request }) => {
  const marker = `webhook check ${deck} ${Date.now()}`;
  const c = await request.post(`${api}/comments`, { data: { version: 1, slide: 'cover', body: marker, author: 'Wanda' } });
  expect(c.status()).toBe(201);
  const { id } = await c.json();
  await request.post(`${api}/comments/${id}/replies`, { data: { body: `re: ${marker}`, author: 'Bob' } });
  // Leave the deck as the other tests expect it.
  await request.post(`${api}/comments/${id}/status`, { data: { status: 'resolved', by: 'Wanda' } });

  type Delivery = { body: string; signature: string };
  let found: Delivery[] = [];
  await expect
    .poll(async () => {
      const all: Delivery[] = await (await fetch(`${webhookSink}/received`)).json();
      found = all.filter((d) => JSON.parse(d.body).commentId === id && JSON.parse(d.body).deckId === deck);
      return found.length;
    })
    .toBe(3);
  const [comment, reply, status] = found.map((d) => JSON.parse(d.body));
  expect(comment).toMatchObject({ kind: 'comment', slide: 'cover', author: 'Wanda', body: marker, url: `${server}/d/${deck}` });
  expect(reply).toMatchObject({ kind: 'reply', author: 'Bob', body: `re: ${marker}` });
  expect(status).toMatchObject({ kind: 'status', status: 'resolved' });
  for (const d of found) {
    expect(d.signature).toBe('sha256=' + createHmac('sha256', webhookSecret).update(d.body).digest('hex'));
  }
});
