import { test, expect } from '@playwright/test';
import { createServer, type Server } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, normalize, resolve } from 'node:path';

// The website (site/) is static: serve it like GitHub Pages would.
const root = resolve(__dirname, '..', '..', 'site');
const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css', '.js': 'text/javascript', '.json': 'application/json',
  '.svg': 'image/svg+xml', '.jpg': 'image/jpeg', '.mp3': 'audio/mpeg',
};
let server: Server;
let base = '';

test.beforeAll(async () => {
  server = createServer(async (req, res) => {
    let path = normalize(decodeURIComponent(new URL(req.url!, 'http://x').pathname));
    if (path.endsWith('/')) path += 'index.html';
    const file = join(root, path);
    if (!file.startsWith(root)) return void res.writeHead(403).end();
    try {
      const body = await readFile(file);
      res.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' }).end(body);
    } catch {
      res.writeHead(404).end();
    }
  });
  await new Promise<void>((ok) => server.listen(0, '127.0.0.1', ok));
  const addr = server.address();
  base = `http://127.0.0.1:${typeof addr === 'object' && addr ? addr.port : 0}`;
});
test.afterAll(() => new Promise<void>((ok) => server.close(() => ok())));

function collectErrors(page: import('@playwright/test').Page) {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('response', (r) => r.url().startsWith(base) && r.status() >= 400 && errors.push(`${r.status()} ${r.url()}`));
  return errors;
}

test('landing page: the loop plays its seven steps, with the real webhook events', async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(base + '/');
  await expect(page.locator('h1')).toContainText('Your agent fixes them.');
  const tabs = page.locator('[data-loop] [role="tab"]');
  await expect(tabs).toHaveCount(7);
  await tabs.nth(3).click();
  await expect(page.locator('#p-ask')).toBeVisible();
  await expect(page.locator('#p-write')).toBeHidden();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#p-live')).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#p-compare img')).toBeVisible();
  await tabs.nth(6).click();
  await expect(page.locator('[data-hooks] .msg')).toHaveCount(5);
  await expect(page.locator('[data-hooks]')).toContainText('published version 2');
  await expect(page.locator('[data-hooks]')).toContainText('3 slides changed: cover, chiffre, fin');
  await page.locator('[data-themes] [data-theme="nyx"]').click();
  await expect(page.locator('[data-shot="cover"]')).toHaveAttribute('src', /theme-nyx-cover/);
  expect(errors).toEqual([]);
});

test('every image of the landing page exists', async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(base + '/');
  const srcs = await page.locator('img').evaluateAll((imgs) => imgs.map((i) => (i as HTMLImageElement).src));
  for (const theme of ['agora', 'nyx', 'fresco']) for (const s of ['cover', 'rhetorique']) srcs.push(`${base}/assets/shots/theme-${theme}-${s}.jpg`);
  for (const src of new Set(srcs)) expect((await page.request.get(src)).status(), src).toBe(200);
  expect(errors).toEqual([]);
});

test('video: plays from the poster, captions follow, seeking and shortcuts work', async ({ page }) => {
  const errors = collectErrors(page);
  await page.goto(base + '/video/');
  await page.waitForFunction(() => (window as any).peithoVideo);
  await page.locator('[data-poster]').click();
  await expect(page.locator('[data-cc]')).toContainText('Agents write slide decks');
  await expect(page.locator('[data-scene="hook"]')).toHaveClass(/on/);
  await page.keyboard.press('c');
  await expect(page.locator('[data-player]')).toHaveClass(/nocc/);
  await page.keyboard.press('c');

  // Jump into the "review" chapter by clicking the seek bar
  const { start } = await page.evaluate(() => (window as any).peithoVideo.scenes.find((s: any) => s.id === 'review'));
  const duration = await page.evaluate(() => (window as any).peithoVideo.duration);
  const bar = await page.locator('[data-seek]').boundingBox();
  await page.mouse.click(bar!.x + (bar!.width * (start + 2)) / duration, bar!.y + bar!.height / 2);
  await expect(page.locator('[data-scene="review"]')).toHaveClass(/on/);
  await expect(page.locator('[data-chapter]')).toHaveText('Review');
  await page.keyboard.press(' ');
  await expect(page.locator('[data-player]')).toHaveClass(/paused/);
  expect(errors).toEqual([]);
});

test('video: ?t= starts at that time, and the embed mode hides the page chrome', async ({ page }) => {
  await page.goto(base + '/video/?embed=1&t=114');
  await page.waitForFunction(() => (window as any).peithoVideo);
  await expect(page.locator('body > header')).toHaveCount(0);
  await expect(page.locator('[data-poster] small')).toContainText('1:54');
  await expect(page.locator('[data-scene="notify"]')).toHaveClass(/on/);
  await page.locator('[data-poster]').click();
  await page.waitForTimeout(1000);
  await expect(page.locator('[data-time]')).toContainText(/^1:5[4-6] /);
});
