import { test, expect } from '@playwright/test';
import { themes, openDeck, current, deckURL } from './helpers';

for (const theme of themes) {
  test.describe(`theme ${theme}`, () => {
    test('loads offline without errors and shows the first slide', async ({ page }) => {
      const problems = await openDeck(page, 'showcase', theme);
      await expect(page.locator('body')).toHaveAttribute('data-theme', theme);
      await expect(page.locator('.pt-slide.is-active')).toHaveCount(1);
      await expect(page.locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'cover');
      await expect(page.locator('.pt-counter')).toHaveText('1 / 8');
      expect(problems).toEqual([]);
    });

    test('every slide fits in the 1280x720 canvas', async ({ page }) => {
      for (const deck of ['showcase', 'edge']) {
        const problems = await openDeck(page, deck, theme);
        const count: number = await page.evaluate(() => (window as any).peitho.count);
        for (let i = 0; i < count; i++) {
          await page.evaluate((n) => (window as any).peitho.go(n), i);
          const overflow = await page.evaluate(() => {
            const s = document.querySelector('.pt-slide.is-active') as HTMLElement;
            const c = s.querySelector('.pt-content') as HTMLElement;
            const box = s.getBoundingClientRect();
            const bad: string[] = [];
            if (c.scrollHeight > c.clientHeight + 1) bad.push(`content scrolls (${c.scrollHeight} > ${c.clientHeight})`);
            for (const el of Array.from(c.querySelectorAll('.pt-b')) as HTMLElement[]) {
              const r = el.getBoundingClientRect();
              if (r.right > box.right + 1 || r.bottom > box.bottom + 1) bad.push(`${el.dataset.sid} overflows`);
            }
            return { id: s.dataset.slideId, bad };
          });
          expect(overflow.bad, `${deck} slide ${overflow.id}`).toEqual([]);
        }
        expect(problems).toEqual([]);
      }
    });

    test('images are inlined and load', async ({ page }) => {
      await openDeck(page, 'showcase', theme, '#/5');
      const side = page.locator('.pt-slide.is-active .pt-side');
      await expect(side).toHaveCount(1);
      const bg = await side.evaluate((el) => getComputedStyle(el).backgroundImage);
      expect(bg).toContain('data:image/svg+xml;base64,');
    });
  });
}

test.describe('navigation', () => {
  test('keyboard moves between slides and updates the hash', async ({ page }) => {
    await openDeck(page, 'showcase', 'agora');
    await page.keyboard.press('ArrowRight');
    expect(await current(page)).toBe(1);
    await expect(page).toHaveURL(/#\/2$/);
    await page.keyboard.press('Space');
    await page.keyboard.press('PageDown');
    expect(await current(page)).toBe(3);
    await page.keyboard.press('ArrowLeft');
    expect(await current(page)).toBe(2);
    await page.keyboard.press('End');
    expect(await current(page)).toBe(7);
    await page.keyboard.press('ArrowRight');
    expect(await current(page)).toBe(7);
    await page.keyboard.press('Home');
    expect(await current(page)).toBe(0);
    await page.keyboard.press('ArrowLeft');
    expect(await current(page)).toBe(0);
  });

  test('buttons navigate and are disabled at the ends', async ({ page }) => {
    await openDeck(page, 'showcase', 'nyx');
    const prev = page.locator('[data-pt-action=prev]');
    const next = page.locator('[data-pt-action=next]');
    await expect(prev).toBeDisabled();
    await next.click();
    await expect(page.locator('.pt-counter')).toHaveText('2 / 8');
    await expect(prev).toBeEnabled();
    await page.keyboard.press('End');
    await expect(next).toBeDisabled();
  });

  test('deep links by number and by slide id', async ({ page }) => {
    await openDeck(page, 'edge', 'agora', '#/3');
    await expect(page.locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'table');
    await page.goto(deckURL('edge', 'agora', '#unicode'));
    await expect(page.locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'unicode');
    await page.goto(deckURL('edge', 'agora', '#/999'));
    await expect(page.locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'last');
  });

  test('back/forward through hash changes', async ({ page }) => {
    await openDeck(page, 'edge', 'agora');
    await page.evaluate(() => { location.hash = '#/4'; });
    await expect(page.locator('.pt-slide.is-active')).toHaveAttribute('data-slide-id', 'unicode');
  });

  test('overview lists slides and jumps to one', async ({ page }) => {
    await openDeck(page, 'showcase', 'fresco');
    await page.keyboard.press('o');
    const overview = page.locator('.pt-overview');
    await expect(overview).toBeVisible();
    await expect(overview.locator('button')).toHaveCount(8);
    await overview.locator('button').nth(5).click();
    await expect(overview).toBeHidden();
    expect(await current(page)).toBe(5);
    await page.keyboard.press('o');
    await page.keyboard.press('Escape');
    await expect(overview).toBeHidden();
  });

  test('speaker notes follow the current slide', async ({ page }) => {
    await openDeck(page, 'edge', 'nyx');
    const panel = page.locator('.pt-notes-panel');
    await expect(panel).toBeHidden();
    await page.keyboard.press('n');
    await expect(panel).toBeVisible();
    await expect(panel).toContainText('the notes');
    await expect(panel.locator('strong')).toHaveText('the notes');
    await page.keyboard.press('ArrowRight');
    await expect(panel).toContainText('No notes for this slide');
  });

  test('help dialog toggles', async ({ page }) => {
    await openDeck(page, 'showcase', 'agora');
    await page.keyboard.press('?');
    await expect(page.locator('.pt-help')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.pt-help')).toBeHidden();
  });

  test('inactive slides are hidden from assistive tech', async ({ page }) => {
    await openDeck(page, 'showcase', 'agora', '#/2');
    await expect(page.locator('.pt-slide[aria-hidden=false]')).toHaveCount(1);
    await expect(page.locator('.pt-slide[aria-hidden=true]')).toHaveCount(7);
  });
});

test.describe('structure', () => {
  test('every content block has a unique, stable sid', async ({ page }) => {
    await openDeck(page, 'edge', 'agora');
    const sids: string[] = await page.$$eval('[data-sid]', (els) => els.map((e) => e.getAttribute('data-sid')!));
    expect(new Set(sids).size).toBe(sids.length);
    for (const want of ['start.start', 'start.p1', 'code.code1', 'table.table1', 'cols.h1', 'cols.p2', 'last.h1']) {
      expect(sids).toContain(want);
    }
    const blocks = await page.$$eval('.pt-content > .pt-b, .pt-col > .pt-b, .pt-header > .pt-b', (els) => els.filter((e) => !e.getAttribute('data-sid')).length);
    expect(blocks).toBe(0);
  });

  test('the code fence keeps its --- lines', async ({ page }) => {
    await openDeck(page, 'edge', 'agora', '#code');
    await expect(page.locator('.pt-slide.is-active pre')).toContainText('title: not a slide break');
    expect(await page.evaluate(() => (window as any).peitho.count)).toBe(6);
  });

  test('exposes a small JS API', async ({ page }) => {
    await openDeck(page, 'edge', 'agora');
    const changes = await page.evaluate(() => {
      const p = (window as any).peitho;
      const seen: number[] = [];
      p.onChange((i: number) => seen.push(i));
      p.next(); p.next(); p.prev(); p.go(5);
      return { seen, current: p.current, count: p.count, version: p.version };
    });
    expect(changes).toEqual({ seen: [1, 2, 1, 5], current: 5, count: 6, version: expect.any(String) });
  });
});

test.describe('viewports', () => {
  for (const size of [{ width: 1920, height: 1080 }, { width: 800, height: 600 }, { width: 390, height: 844 }]) {
    test(`stage is scaled to fit ${size.width}x${size.height}`, async ({ page }) => {
      await page.setViewportSize(size);
      await openDeck(page, 'showcase', 'agora');
      const box = await page.locator('.pt-slide.is-active').boundingBox();
      expect(box).not.toBeNull();
      expect(box!.width).toBeLessThanOrEqual(size.width + 1);
      expect(box!.height).toBeLessThanOrEqual(size.height + 1);
      expect(Math.abs(box!.width / box!.height - 16 / 9)).toBeLessThan(0.01);
      expect(Math.max(box!.width / size.width, box!.height / size.height)).toBeGreaterThan(0.98);
    });
  }
});

test('print media shows every slide on its own page', async ({ page }) => {
  await openDeck(page, 'showcase', 'agora');
  await page.emulateMedia({ media: 'print' });
  const visible = await page.$$eval('.pt-slide', (els) => els.filter((e) => getComputedStyle(e).display !== 'none').length);
  expect(visible).toBe(8);
  await expect(page.locator('.pt-controls')).toBeHidden();
});
