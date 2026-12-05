import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, rmSync, cpSync, readdirSync, openSync } from 'node:fs';
import { join, resolve } from 'node:path';

export const root = resolve(__dirname, '..');
export const out = resolve(__dirname, '.out');
export const themes = ['agora', 'nyx', 'fresco'];

/**
 * Builds the peitho binary, then builds every fixture deck in every built-in
 * theme. Tests open the resulting files with file:// URLs, exactly as a user
 * would open a single-file deck.
 */
export default function globalSetup() {
  const bin = resolve(__dirname, '.bin', process.platform === 'win32' ? 'peitho.exe' : 'peitho');
  const prebuilt = process.env.PEITHO_BIN;
  const peitho = prebuilt ? resolve(prebuilt) : bin;
  if (!prebuilt) {
    execFileSync('go', ['build', '-o', bin, './cmd/peitho'], { cwd: root, stdio: 'inherit' });
  }

  rmSync(out, { recursive: true, force: true });
  mkdirSync(out, { recursive: true });

  // The starter deck from "peitho new" is the showcase of every layout.
  const showcase = join(out, 'showcase');
  execFileSync(peitho, ['new', showcase], { stdio: 'inherit' });

  const fixtures = resolve(__dirname, 'fixtures');
  const decks: Record<string, string> = { showcase: join(showcase, 'slides.md') };
  for (const f of readdirSync(fixtures)) {
    if (f.endsWith('.md')) decks[f.replace(/\.md$/, '')] = join(fixtures, f);
  }
  cpSync(fixtures, join(out, 'fixtures'), { recursive: true });

  for (const [name, path] of Object.entries(decks)) {
    for (const theme of themes) {
      execFileSync(peitho, ['build', path, '--theme', theme, '-o', join(out, `${name}-${theme}.html`)], { stdio: 'inherit' });
    }
  }

  return startReviewServer(peitho, decks.showcase);
}

export const reviewServer = 'http://127.0.0.1:8799';

/** One review deck per browser project, so that projects running in parallel do not share comments. */
export const reviewDecks: Record<string, number> = { chromium: 1, firefox: 2, webkit: 3 };

/** Starts "peitho serve" on a fresh data folder and publishes the showcase deck once per browser. */
async function startReviewServer(peitho: string, deck: string) {
  const data = join(out, 'server-data');
  mkdirSync(data, { recursive: true });
  const log = openSync(join(out, 'server.log'), 'w');
  const proc = spawn(peitho, ['serve', '--addr', '127.0.0.1:8799', '--data', data], { stdio: ['ignore', log, log] });
  const deadline = Date.now() + 15_000;
  for (;;) {
    try {
      const r = await fetch(`${reviewServer}/healthz`);
      if (r.ok) break;
    } catch {
      /* not up yet */
    }
    if (Date.now() > deadline) {
      proc.kill();
      throw new Error('peitho serve did not start');
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  for (let i = 0; i < Object.keys(reviewDecks).length; i++) {
    execFileSync(peitho, ['publish', deck, '--server', reviewServer, '--new', '-m', 'e2e'], { stdio: 'inherit' });
  }
  return async () => {
    proc.kill();
  };
}
