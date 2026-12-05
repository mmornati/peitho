import { expect, type Page } from '@playwright/test';
import { pathToFileURL } from 'node:url';
import { resolve } from 'node:path';

export const themes = ['agora', 'nyx', 'fresco'] as const;
export const out = resolve(__dirname, '..', '.out');

export function deckURL(name: string, theme: string, hash = ''): string {
  return pathToFileURL(resolve(out, `${name}-${theme}.html`)).href + hash;
}

/**
 * Opens a built deck and fails the test on any console error, page error or
 * network request that is not a file: or data: URL (a single-file deck must
 * work offline).
 */
export async function openDeck(page: Page, name: string, theme: string, hash = '') {
  const problems: string[] = [];
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  page.on('console', (m) => {
    if (m.type() === 'error') problems.push(`console: ${m.text()}`);
  });
  await page.route('**/*', (route) => {
    const url = route.request().url();
    if (url.startsWith('file:') || url.startsWith('data:')) return route.continue();
    problems.push(`network: ${url}`);
    return route.abort();
  });
  await page.goto(deckURL(name, theme, hash));
  await expect(page.locator('body')).toHaveAttribute('data-pt-ready', 'true');
  return problems;
}

export async function current(page: Page): Promise<number> {
  return page.evaluate(() => (window as any).peitho.current);
}
