// Plays the whole Peitho review loop against a real server and captures the
// screenshots and data used by the website and the explainer video.
//
//   go build -o /tmp/peitho ./cmd/peitho
//   node site/scripts/capture.mjs /tmp/peitho
//
// Writes site/assets/shots/*.jpg and site/assets/shots/loop.json, and the
// diff and overlay screenshots of the docs (docs/assets/diff.jpg, live.jpg, overlay.jpg).
import { spawn, execFileSync } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtempSync, readFileSync, writeFileSync, mkdirSync, copyFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, '..', '..');
// Playwright comes from the e2e suite: cd e2e && npm ci
const { chromium } = createRequire(join(root, 'e2e', 'package.json'))('@playwright/test');
const out = join(root, 'site', 'assets', 'shots');
mkdirSync(out, { recursive: true });
const peitho = resolve(process.argv[2] ?? 'peitho');
const base = 'http://127.0.0.1:8820';
const work = mkdtempSync(join(tmpdir(), 'peitho-site-'));

// A webhook receiver, as Slack or Google Chat would be.
const hooks = [];
const sink = createServer((req, res) => {
  let b = '';
  req.on('data', (c) => (b += c));
  req.on('end', () => {
    hooks.push(JSON.parse(b));
    res.statusCode = 204;
    res.end();
  });
});
await new Promise((ok) => sink.listen(8821, '127.0.0.1', ok));

const server = spawn(peitho, ['serve', '--addr', '127.0.0.1:8820', '--data', join(work, 'data')], {
  env: { ...process.env, PEITHO_WEBHOOKS: 'http://127.0.0.1:8821/hook' },
  stdio: 'inherit',
});
for (let i = 0; ; i++) {
  try {
    if ((await fetch(base + '/healthz')).ok) break;
  } catch {}
  if (i > 100) throw new Error('server did not start');
  await new Promise((r) => setTimeout(r, 100));
}

// 1. The agent wrote the deck; it is published.
const deckDir = join(work, 'demo');
mkdirSync(deckDir);
const v1 = readFileSync(join(root, 'examples', 'demo', 'slides.md'), 'utf8');
writeFileSync(join(deckDir, 'slides.md'), v1);
execFileSync(peitho, ['publish', '--server', base, '--new', '-m', 'First draft'], { cwd: deckDir }).toString();

const api = `${base}/api/decks/1`;
const post = async (path, body) => {
  const r = await fetch(api + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
  return r.json();
};

// 2. Reviewers comment and edit on the rendered deck.
const c1 = await post('/comments', { version: 1, slide: 'chiffre', sid: 'chiffre.h1', quote: '3', body: 'A big "3" alone says nothing. Name the three levers under it: ethos, pathos, logos.', author: 'Sophie Laurent' });
const c2 = await post('/comments', { version: 1, slide: 'fin', sid: 'fin.h1', quote: 'Merci !', body: 'Add the repository link here so people can try it after the talk.', author: 'Karim Benali' });
const e1 = await post('/edits', {
  version: 1, slide: 'cover', sid: 'cover.p1',
  before: 'La déesse grecque de la persuasion, et pourquoi elle donne son nom à un outil de slides',
  after: 'La déesse grecque de la persuasion, et l’outil de slides qui porte son nom',
  author: 'Sophie Laurent',
});

const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await ctx.newPage();
// The deck frame is sandboxed, without storage: only the review page keeps the name.
await ctx.addInitScript(() => { try { localStorage.setItem('peitho.reviewer', 'Marco'); } catch { /* sandboxed frame */ } });
const shot = (name) => page.screenshot({ path: join(out, name + '.jpg'), type: 'jpeg', quality: 82 });
const open = async (hash) => {
  await page.goto('about:blank');
  await page.goto(`${base}/d/1${hash}`);
  await page.frameLocator('#prv-deck').locator('body[data-pt-ready="true"]').waitFor();
  await page.waitForTimeout(400);
};

// The same Markdown in each built-in theme, as a single offline HTML file.
for (const theme of ['agora', 'nyx', 'fresco']) {
  const file = join(work, `demo-${theme}.html`);
  execFileSync(peitho, ['build', join(deckDir, 'slides.md'), '--theme', theme, '-o', file]);
  for (const [name, n] of [['cover', 1], ['rhetorique', 4]]) {
    await page.goto('about:blank');
    await page.goto(`file://${file}#/${n}`);
    await page.locator('body[data-pt-ready="true"]').waitFor();
    await page.waitForTimeout(300);
    await page.screenshot({ path: join(out, `theme-${theme}-${name}.jpg`), type: 'jpeg', quality: 80 });
  }
}

await page.goto(base + '/');
await page.waitForTimeout(300);
await page.screenshot({ path: join(out, 'dashboard.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 260 } });
for (const [name, n] of [['slide-cover', 1], ['slide-rhetorique', 4], ['slide-chiffre-v1', 5], ['slide-boucle', 7]]) {
  await open(`#/${n}`);
  await shot(name);
}
await open('#/5');
const crop = { x: 40, y: 190, width: 900, height: 500 }; // the part of the slide the review changes
await page.screenshot({ path: join(out, 'compare-v1.jpg'), type: 'jpeg', quality: 85, clip: crop });
await open('#/5');
await page.keyboard.press('c');
await page.waitForTimeout(500);
await shot('review-v1');
await open('#/1');
await page.keyboard.press('c');
await page.waitForTimeout(500);
await shot('review-edit');

// Reviewing together: Sophie is on the same slide as Marco, Karim on another.
const others = [];
for (const [name, hash] of [['Sophie Laurent', '#/5'], ['Karim Benali', '#/8']]) {
  const c = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await c.addInitScript((n) => { try { localStorage.setItem('peitho.reviewer', n); } catch { /* sandboxed frame */ } }, name);
  const p = await c.newPage();
  await p.goto(`${base}/d/1${hash}`);
  await p.frameLocator('#prv-deck').locator('body[data-pt-ready="true"]').waitFor();
  others.push(p);
}
await open('#/5');
await page.keyboard.press('c');
await page.locator('[data-prv="people"] .prv-person').nth(1).waitFor();
await page.waitForTimeout(500);
await shot('review-live');
copyFileSync(join(out, 'review-live.jpg'), join(root, 'docs', 'assets', 'live.jpg'));
for (const p of others) {
  await p.goto('about:blank');
  await p.context().close();
}

// 3. "Fix deck 1": the agent works through MCP, like Claude Code would.
let session = '';
let rpcId = 0;
const mcp = async (method, params) => {
  const r = await fetch(base + '/mcp', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', ...(session && { 'Mcp-Session-Id': session }) },
    body: JSON.stringify({ jsonrpc: '2.0', id: ++rpcId, method, params }),
  });
  session = r.headers.get('mcp-session-id') ?? session;
  const text = await r.text();
  const data = text.includes('data:') ? text.split('\n').filter((l) => l.startsWith('data:')).map((l) => l.slice(5)).join('') : text;
  const msg = JSON.parse(data);
  if (msg.error) throw new Error(JSON.stringify(msg.error));
  return msg.result;
};
const tool = async (name, args) => {
  const res = await mcp('tools/call', { name, arguments: args });
  if (res.isError) throw new Error(`${name}: ${JSON.stringify(res.content)}`);
  return res.structuredContent ?? res.content;
};
await mcp('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'site-capture', version: '1' } });
await fetch(base + '/mcp', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', 'Mcp-Session-Id': session }, body: JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' }) });
const feedback = await tool('get_feedback', { deck: 1 });
if (feedback.openComments !== 2 || feedback.pendingEdits !== 1) throw new Error('unexpected feedback: ' + JSON.stringify(feedback));

const v2 = v1
  .replace('La déesse grecque de la persuasion, et pourquoi elle donne son nom à un outil de slides', 'La déesse grecque de la persuasion, et l’outil de slides qui porte son nom')
  .replace('leviers, un seul objectif : convaincre', '**Ethos · Pathos · Logos**\n\nleviers, un seul objectif : convaincre')
  .replace('Appuyez sur **C** pour ouvrir la revue et laisser un commentaire', 'Appuyez sur **C** pour ouvrir la revue et laisser un commentaire\n\n**github.com/mmornati/peitho**');
const agent = 'Claude for Marco';
await tool('publish_deck', { deck: 1, markdown: v2, message: 'Apply review: name the three levers, add the repo link, reword the cover', author: agent });
await tool('resolve_comment', { deck: 1, comment: c1.id, reply: 'Done in v2: "Ethos · Pathos · Logos" now sits under the 3.', author: agent });
await tool('resolve_comment', { deck: 1, comment: c2.id, reply: 'Done in v2: the repository link is on the closing slide.', author: agent });
await tool('set_edit_status', { deck: 1, edit: e1.id, status: 'applied', note: 'Applied as written.' });

// 4. Version 2 is live for everyone.
await open('#/5');
await shot('slide-chiffre-v2');
await page.screenshot({ path: join(out, 'compare-v2.jpg'), type: 'jpeg', quality: 85, clip: crop });
await page.keyboard.press('c');
await page.waitForTimeout(500);
await shot('review-v2');
await open('#/8');
await shot('slide-fin-v2');
await page.goto(base + '/');
await page.waitForTimeout(300);
await page.screenshot({ path: join(out, 'dashboard-v2.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 260 } });

// 5. What changed between v1 and v2, side by side, as text and as Markdown.
const diff = await tool('get_diff', { deck: 1 });
if (diff.diff.summaryText !== '3 slides changed: cover, chiffre, fin') throw new Error('unexpected diff: ' + diff.diff.summaryText);
await page.goto(base + '/d/1/diff?from=1&to=2&slide=chiffre');
await page.frameLocator('iframe[data-side=to]').locator('.pt-slide.is-active [data-sid="chiffre.p1"]').waitFor();
await page.waitForTimeout(800);
await page.screenshot({ path: join(out, 'diff-slides.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 640 } });
copyFileSync(join(out, 'diff-slides.jpg'), join(root, 'docs', 'assets', 'diff.jpg'));
await page.locator('[data-mode=text]').click();
await page.waitForTimeout(300);
await page.screenshot({ path: join(out, 'diff-text.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 720 } });
await page.locator('[data-mode=markdown]').click();
await page.waitForTimeout(300);
await page.screenshot({ path: join(out, 'diff-markdown.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 800 } });

await new Promise((r) => setTimeout(r, 1500)); // webhooks are sent in the background
// The website shows these events. They are written from this script's own
// scenario, after checking that the server really sent exactly them.
const title = 'Peitho, déesse de la persuasion';
const ev = (kind, o) => ({ kind, deckId: 1, deckTitle: title, ...o });
const expected = [
  ev('version', { version: 1, author: '', agent: false, body: 'First draft' }),
  ev('comment', { commentId: c1.id, version: 1, slide: 'chiffre', author: 'Sophie Laurent', agent: false, body: c1.body }),
  ev('comment', { commentId: c2.id, version: 1, slide: 'fin', author: 'Karim Benali', agent: false, body: c2.body }),
  ev('version', { version: 2, author: agent, agent: true, body: 'Apply review: name the three levers, add the repo link, reword the cover', changes: '3 slides changed: cover, chiffre, fin' }),
  ev('reply', { commentId: c1.id, slide: 'chiffre', author: agent, agent: true, body: 'Done in v2: "Ethos · Pathos · Logos" now sits under the 3.' }),
  ev('status', { commentId: c1.id, version: 2, slide: 'chiffre', author: agent, agent: true, status: 'resolved' }),
  ev('reply', { commentId: c2.id, slide: 'fin', author: agent, agent: true, body: 'Done in v2: the repository link is on the closing slide.' }),
  ev('status', { commentId: c2.id, version: 2, slide: 'fin', author: agent, agent: true, status: 'resolved' }),
];
const keys = ['kind', 'deckId', 'deckTitle', 'version', 'commentId', 'slide', 'author', 'agent', 'body', 'status', 'changes'];
const norm = (e) => JSON.stringify(keys.map((k) => e[k] ?? (k === 'agent' ? false : ['author', 'body', 'slide', 'status', 'changes'].includes(k) ? '' : 0)));
if (hooks.length !== expected.length || hooks.some((h, i) => norm(h) !== norm(expected[i]))) {
  throw new Error('webhook events differ from the scenario:\n' + hooks.map(norm).join('\n'));
}
writeFileSync(join(out, 'loop.json'), JSON.stringify({ hooks: expected }, null, 2) + '\n');

// 6. The overlay: v1 → v2 in difference mode, then a theme change (v3, Nyx)
// with the swipe.
const overlay = async (url, name) => {
  await page.goto(url);
  await page.frameLocator('iframe[data-side=to]').locator('.pt-slide.is-active').waitFor();
  await page.frameLocator('iframe[data-side=from]').locator('.pt-slide.is-active').waitFor();
  await page.waitForTimeout(1200);
  await page.screenshot({ path: join(out, name + '.jpg'), type: 'jpeg', quality: 82, clip: { x: 0, y: 0, width: 1440, height: 760 } });
};
await overlay(base + '/d/1/diff?from=1&to=2&slide=chiffre&view=overlay&blend=difference', 'diff-difference');
await tool('publish_deck', { deck: 1, markdown: v2.replace(/^theme: .*$/m, 'theme: nyx'), message: 'Try the dark theme', author: 'Marco' });
await overlay(base + '/d/1/diff?from=2&to=3&slide=rhetorique&view=overlay&blend=swipe', 'diff-overlay');
copyFileSync(join(out, 'diff-overlay.jpg'), join(root, 'docs', 'assets', 'overlay.jpg'));

await browser.close();
server.kill();
sink.close();
console.log(`captured ${hooks.length} webhook events into ${out}`);
