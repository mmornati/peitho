import { test, expect } from '@playwright/test';
import { diffDecks, demoV1Subtitle, demoV2Subtitle, lookDecks, webhookSink } from '../global-setup';

const server = 'http://127.0.0.1:8799';
let deck = 4;

test.beforeEach(({}, info) => {
  deck = diffDecks[info.project.name] ?? 4;
});

test.describe.configure({ mode: 'serial' });

test('the API, the page and the frames show what the review changed', async ({ page, request }) => {
  // A reviewer's comment, resolved by the agent in v2, is linked to the change.
  const api = `${server}/api/decks/${deck}`;
  const c = await request.post(`${api}/comments`, { data: { version: 1, slide: 'chiffre', sid: 'chiffre.h1', body: 'Name the three levers', author: 'Sophie' } });
  const { id } = await c.json();
  await request.post(`${api}/comments/${id}/replies`, { data: { body: 'Done in v2', author: 'Claude for Marco', agent: true } });
  await request.post(`${api}/comments/${id}/status`, { data: { status: 'resolved', by: 'Claude for Marco' } });

  const d = await (await request.get(`${api}/diff`)).json();
  expect(d.summaryText).toBe('3 slides changed: cover, chiffre, fin');
  expect(d.from.number).toBe(1);
  expect(d.to.number).toBe(2);
  expect(d.comments.map((x: any) => x.id)).toEqual([id]);

  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto(`${server}/d/${deck}/diff`);
  await expect(page.locator('[data-summary]')).toHaveText('3 slides changed: cover, chiffre, fin');
  // The first changed slide is selected; the nav marks the three changed slides.
  await expect(page.locator('.pd-slide[aria-current=true]')).toHaveAttribute('data-slide', 'cover');
  await expect(page.locator('.pd-slide .pd-badge.modified')).toHaveCount(3);
  await expect(page.locator('.pd-change[data-sid="cover.p1"] del')).toHaveText('pourquoi elle donne son nom à un outil de slides');
  await expect(page.locator('.pd-change[data-sid="cover.p1"] ins')).toHaveText('l’outil de slides qui porte son nom');

  // Both sides render the real slide; the new side outlines the changed element.
  const from = page.frameLocator('iframe[data-side=from]');
  const to = page.frameLocator('iframe[data-side=to]');
  await expect(from.locator('.pt-slide.is-active [data-sid="cover.p1"]')).toHaveText(demoV1Subtitle);
  await expect(to.locator('.pt-slide.is-active [data-sid="cover.p1"]')).toHaveText(demoV2Subtitle);
  await expect(to.locator('[data-sid="cover.p1"]')).toHaveCSS('outline-style', 'solid');
  await expect(to.locator('.pt-controls')).toBeHidden();

  // Another slide: an added paragraph, a renumbered one, and the comment it answers.
  await page.locator('.pd-slide[data-slide=chiffre]').click();
  await expect(page.locator('.pd-change[data-sid="chiffre.p1"]')).toHaveAttribute('data-status', 'added');
  await expect(page.locator('.pd-change[data-sid="chiffre.p2"]')).toHaveAttribute('data-status', 'moved');
  await expect(page.locator(`.pd-fb[data-comment="${id}"]`)).toContainText('Name the three levers');
  await expect(page.locator(`.pd-fb[data-comment="${id}"] .pd-reply`)).toContainText('Done in v2');
  await expect(to.locator('[data-sid="chiffre.p1"]')).toHaveCSS('outline-style', 'dashed');
  expect(page.url()).toContain('slide=chiffre');

  // Highlights can be turned off.
  await page.locator('#pd-marks').uncheck();
  await expect(page.frameLocator('iframe[data-side=to]').locator('[data-sid="chiffre.p1"]')).toHaveCSS('outline-style', 'none');

  // Text and Markdown views.
  await page.locator('[data-mode=text]').click();
  await expect(page.locator('section[data-slide]')).toHaveCount(3);
  await page.locator('[data-mode=markdown]').click();
  await expect(page.locator('.pd-md tr.add')).toHaveCount(5);
  await expect(page.locator('.pd-md tr.del')).toHaveCount(1);
  await page.locator('.pd-md tr.hunk button', { hasText: 'slide fin' }).click();
  await expect(page.locator('.pd-slide[aria-current=true]')).toHaveAttribute('data-slide', 'fin');

  // Comparing a version with itself shows no change.
  await page.locator('#pd-from').selectOption('2');
  await expect(page.locator('[data-summary]')).toHaveText('no visible change');
  expect(errors).toEqual([]);
});

test('the deck view and the dashboard link to the changes', async ({ page }) => {
  await page.goto(`${server}/d/${deck}`);
  await expect(page.locator('[data-prv=changes]')).toHaveAttribute('href', `/d/${deck}/diff?from=1&to=2`);
  await page.goto(server + '/');
  await expect(page.locator(`tr[data-deck="${deck}"] a.changes`)).toHaveAttribute('href', `/d/${deck}/diff`);
});

test('the version webhook sums up the changes and links to them', async () => {
  let hook: any;
  await expect
    .poll(async () => {
      const all: { body: string }[] = await (await fetch(`${webhookSink}/received`)).json();
      hook = all.map((x) => JSON.parse(x.body)).find((e) => e.kind === 'version' && e.deckId === deck && e.version === 2);
      return Boolean(hook);
    })
    .toBe(true);
  expect(hook.changes).toBe('3 slides changed: cover, chiffre, fin');
  expect(hook.diffUrl).toBe(`${server}/d/${deck}/diff?from=1&to=2`);
});

test('the overlay lays one version over the other, pixel on pixel', async ({ page }) => {
  await page.goto(`${server}/d/${deck}/diff?slide=cover`);
  await expect(page.locator('[data-styles]')).toHaveCount(0); // only the text changed
  await page.locator('[data-view=overlay]').click();
  await expect(page).toHaveURL(/view=overlay&blend=difference/);
  const over = page.locator('.pd-overlay iframe[data-side=to]');
  await expect(over).toHaveCSS('mix-blend-mode', 'difference');
  await expect(page.locator('.pd-overlay iframe[data-side=from]')).toHaveAttribute('src', /side=from&marks=0#\/cover$/);
  await expect(page.locator('#pd-mix')).toBeDisabled();

  await page.locator('[data-blend=fade]').click();
  await expect(over).toHaveCSS('mix-blend-mode', 'normal');
  await page.locator('#pd-mix').fill('20');
  await expect(over).toHaveCSS('opacity', '0.2');

  await page.locator('[data-blend=swipe]').click();
  await page.locator('#pd-mix').fill('70');
  await expect(over).toHaveCSS('clip-path', 'inset(0px 0px 0px 70%)');
  await expect(page.locator('.pd-handle')).toBeVisible();
  await expect(page.locator('[data-overlay-help]')).toHaveText('v1 on the left of the line, v2 on the right.');

  await page.locator('[data-view=side]').click();
  await expect(page.locator('.pd-panes iframe')).toHaveCount(2);
});

test('a theme change is caught even when no text changed', async ({ page, request }, info) => {
  const look = lookDecks[info.project.name] ?? 10;
  const d = await (await request.get(`${server}/api/decks/${look}/diff`)).json();
  expect(d.stylesChanged).toBe(true);
  expect(d.summaryText).toBe('no text change, but the look changed (theme or styles)');
  await page.goto(`${server}/d/${look}/diff`);
  await page.locator('[data-styles]').click();
  await expect(page.locator('.pd-overlay[data-blend=difference]')).toBeVisible();
  await expect(page).toHaveURL(/view=overlay/);
});
