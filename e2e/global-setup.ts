import { execFileSync } from 'node:child_process';
import { mkdirSync, rmSync, cpSync, readdirSync } from 'node:fs';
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
}
