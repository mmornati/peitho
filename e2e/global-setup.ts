import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { request } from '@playwright/test';
import { createServer } from 'node:http';
import { mkdirSync, rmSync, cpSync, readdirSync, openSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

export const root = resolve(__dirname, '..');
export const out = resolve(__dirname, '.out');
export const themes = ['agora', 'nyx', 'fresco'];

/**
 * Builds the peitho binary, then builds every fixture deck in every built-in
 * theme. Tests open the resulting files with file:// URLs, exactly as a user
 * would open a single-file deck.
 */
export default async function globalSetup() {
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

  const stopSink = await startWebhookSink();
  const stopOpen = await startReviewServer(peitho, decks.showcase);
  const stopSSO = await startSSOServer(peitho, decks.showcase);
  const stopSAML = await startSAMLServer(peitho);
  const stopGitHub = await startGitHubServer(peitho);
  return async () => {
    await stopGitHub();
    await stopOpen();
    await stopSSO();
    await stopSAML();
    await stopSink();
  };
}

async function waitFor(url: string, proc: ChildProcess, what: string) {
  const deadline = Date.now() + 30_000;
  for (;;) {
    try {
      const r = await fetch(url);
      if (r.ok) return;
    } catch {
      /* not up yet */
    }
    if (Date.now() > deadline) {
      proc.kill();
      throw new Error(`${what} did not start`);
    }
    await new Promise((r) => setTimeout(r, 200));
  }
}

export const ssoServer = 'http://127.0.0.1:8797';
export const fakeIdP = 'http://127.0.0.1:8798';
/** Lists, as JSON, the emails the fake SMTP server received. */
export const mailbox = 'http://127.0.0.1:8792';

/** One SSO deck per browser project, owned by alice@example.com. */
export const ssoDecks: Record<string, number> = { chromium: 1, firefox: 2, webkit: 3 };
/** The deck published after those, whose script tries to use the reader's session. */
export const ssoTrapDeck = Object.keys(ssoDecks).length + 1;

/**
 * Starts a fake OpenID Connect provider and "peitho serve" with sign-in on,
 * signs alice in with "peitho login" (the browser part is played by an API
 * request context) and publishes one deck per browser as alice.
 */
async function startSSOServer(peitho: string, deck: string) {
  const idpBin = resolve(__dirname, '.bin', process.platform === 'win32' ? 'fakeidp.exe' : 'fakeidp');
  execFileSync('go', ['build', '-o', idpBin, './internal/auth/fakeidp/cmd'], { cwd: root, stdio: 'inherit' });
  const idpLog = openSync(join(out, 'fakeidp.log'), 'w');
  const idp = spawn(idpBin, ['-addr', '127.0.0.1:8798', '-client', 'peitho-e2e', '-redirect', `${ssoServer}/auth/callback`], { stdio: ['ignore', idpLog, idpLog] });
  await waitFor(`${fakeIdP}/.well-known/openid-configuration`, idp, 'fake OIDC provider');

  // Email notifications of the SSO server go to a fake SMTP server.
  const smtpBin = resolve(__dirname, '.bin', process.platform === 'win32' ? 'fakesmtp.exe' : 'fakesmtp');
  execFileSync('go', ['build', '-o', smtpBin, './internal/notify/fakesmtp/cmd'], { cwd: root, stdio: 'inherit' });
  const smtpLog = openSync(join(out, 'fakesmtp.log'), 'w');
  const smtp = spawn(smtpBin, ['-addr', '127.0.0.1:8793', '-http', '127.0.0.1:8792'], { stdio: ['ignore', smtpLog, smtpLog] });
  await waitFor(`${mailbox}/`, smtp, 'fake SMTP server');

  const data = join(out, 'sso-data');
  mkdirSync(data, { recursive: true });
  const log = openSync(join(out, 'sso-server.log'), 'w');
  const proc = spawn(
    peitho,
    ['serve', '--addr', '127.0.0.1:8797', '--data', data, '--url', ssoServer, '--oidc-issuer', fakeIdP,
      '--oidc-client-id', 'peitho-e2e', '--allowed-domains', 'example.com'],
    {
      stdio: ['ignore', log, log],
      env: { ...process.env, PEITHO_SMTP_URL: 'smtp://127.0.0.1:8793', PEITHO_EMAIL_FROM: 'Peitho <peitho@example.com>', PEITHO_EMAIL_DIGEST: '1s' },
    },
  );
  await waitFor(`${ssoServer}/healthz`, proc, 'peitho serve with SSO');

  // peitho login: the CLI prints the URL and waits for the loopback callback.
  const config = join(out, 'alice-config');
  const env = { ...process.env, PEITHO_CONFIG_DIR: config };
  const login = spawn(peitho, ['login', '--server', ssoServer, '--no-browser'], { env });
  let printed = '';
  const url = await new Promise<string>((ok, fail) => {
    login.stdout.on('data', (b) => {
      printed += b.toString();
      const m = printed.match(/(http:\/\/127\.0\.0\.1:8797\/auth\/cli\?\S+)/);
      if (m) ok(m[1]);
    });
    login.on('exit', (code) => fail(new Error(`peitho login exited (${code}): ${printed}`)));
  });
  const browser = await request.newContext();
  await browser.get(`${ssoServer}/auth/login?login_hint=alice@example.com&next=/`);
  const consent = await browser.get(url);
  if (!(await consent.text()).includes('Connect the Peitho CLI?')) throw new Error('CLI consent page not shown');
  const q = new URL(url).searchParams;
  await browser.post(`${ssoServer}/auth/cli`, { form: { port: q.get('port')!, state: q.get('state')! } });
  await new Promise<void>((ok, fail) => {
    if (login.exitCode !== null) return login.exitCode === 0 ? ok() : fail(new Error(printed));
    login.on('exit', (code) => (code === 0 ? ok() : fail(new Error(`peitho login failed: ${printed}`))));
  });
  await browser.dispose();

  for (let i = 0; i < Object.keys(ssoDecks).length; i++) {
    execFileSync(peitho, ['publish', deck, '--server', ssoServer, '--new', '-m', 'e2e'], { stdio: 'inherit', env });
  }
  // A deck whose script tries to use the reader's session (see isolation.spec.ts).
  execFileSync(peitho, ['publish', resolve(__dirname, 'fixtures', 'trap', 'slides.md'), '--server', ssoServer, '--new', '-m', 'trap'], { stdio: 'inherit', env });
  return async () => {
    proc.kill();
    idp.kill();
    smtp.kill();
  };
}

export const samlServer = 'http://127.0.0.1:8794';
export const fakeSAML = 'http://127.0.0.1:8795';

/** Starts a fake SAML identity provider and "peitho serve" signing in with it. */
async function startSAMLServer(peitho: string) {
  const idpBin = resolve(__dirname, '.bin', process.platform === 'win32' ? 'fakesaml.exe' : 'fakesaml');
  execFileSync('go', ['build', '-o', idpBin, './internal/auth/fakesaml/cmd'], { cwd: root, stdio: 'inherit' });
  const idpLog = openSync(join(out, 'fakesaml.log'), 'w');
  const idp = spawn(idpBin, ['-addr', '127.0.0.1:8795'], { stdio: ['ignore', idpLog, idpLog] });
  await waitFor(`${fakeSAML}/metadata`, idp, 'fake SAML identity provider');

  const data = join(out, 'saml-data');
  mkdirSync(data, { recursive: true });
  const log = openSync(join(out, 'saml-server.log'), 'w');
  const proc = spawn(
    peitho,
    ['serve', '--addr', '127.0.0.1:8794', '--data', data, '--url', samlServer, '--saml-metadata', `${fakeSAML}/metadata`,
      '--allowed-domains', 'example.com'],
    { stdio: ['ignore', log, log] },
  );
  await waitFor(`${samlServer}/healthz`, proc, 'peitho serve with SAML');
  return async () => {
    proc.kill();
    idp.kill();
  };
}

export const githubServer = 'http://127.0.0.1:8802';
export const fakeGitHub = 'http://127.0.0.1:8801';

/** Starts a fake GitHub and "peitho serve" signing in with it. */
async function startGitHubServer(peitho: string) {
  const ghBin = resolve(__dirname, '.bin', process.platform === 'win32' ? 'fakegithub.exe' : 'fakegithub');
  execFileSync('go', ['build', '-o', ghBin, './internal/auth/fakegithub/cmd'], { cwd: root, stdio: 'inherit' });
  const ghLog = openSync(join(out, 'fakegithub.log'), 'w');
  const gh = spawn(ghBin, ['-addr', '127.0.0.1:8801', '-redirect', `${githubServer}/auth/callback`], { stdio: ['ignore', ghLog, ghLog] });
  await waitFor(`${fakeGitHub}/`, gh, 'fake GitHub');

  const data = join(out, 'github-data');
  mkdirSync(data, { recursive: true });
  const log = openSync(join(out, 'github-server.log'), 'w');
  const proc = spawn(
    peitho,
    ['serve', '--addr', '127.0.0.1:8802', '--data', data, '--url', githubServer,
      '--github-client-id', 'peitho-e2e', '--github-url', fakeGitHub, '--github-api-url', fakeGitHub,
      '--allowed-emails', 'dana@example.com,unverified@example.com'],
    { stdio: ['ignore', log, log], env: { ...process.env, PEITHO_GITHUB_CLIENT_SECRET: 'e2e-secret' } },
  );
  await waitFor(`${githubServer}/healthz`, proc, 'peitho serve with GitHub sign-in');
  return async () => {
    proc.kill();
    gh.kill();
  };
}

export const webhookSink = 'http://127.0.0.1:8796';
export const webhookSecret = 'e2e-secret';

/**
 * A webhook receiver for the review server: POST stores the payload and its
 * signature, GET /received lists what arrived.
 */
async function startWebhookSink() {
  const received: { body: string; signature: string }[] = [];
  const srv = createServer((req, res) => {
    if (req.method === 'GET' && req.url === '/received') {
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify(received));
      return;
    }
    let body = '';
    req.on('data', (c) => (body += c));
    req.on('end', () => {
      received.push({ body, signature: String(req.headers['x-peitho-signature'] ?? '') });
      res.statusCode = 204;
      res.end();
    });
  });
  await new Promise<void>((ok) => srv.listen(8796, '127.0.0.1', ok));
  return () => new Promise<void>((ok) => srv.close(() => ok()));
}

export const reviewServer = 'http://127.0.0.1:8799';

/** One review deck per browser project, so that projects running in parallel do not share comments. */
export const reviewDecks: Record<string, number> = { chromium: 1, firefox: 2, webkit: 3 };

/** Decks with two versions (the demo before and after its review), one per browser, for the diff view. */
export const diffDecks: Record<string, number> = { chromium: 4, firefox: 5, webkit: 6 };

/** Decks whose v2 only changes the theme (the look, not the text), one per browser. */
export const lookDecks: Record<string, number> = { chromium: 10, firefox: 11, webkit: 12 };

/** Decks for the live (real-time) tests, one per browser. */
export const liveDecks: Record<string, number> = { chromium: 7, firefox: 8, webkit: 9 };

export const demoV1Subtitle = 'La déesse grecque de la persuasion, et pourquoi elle donne son nom à un outil de slides';
export const demoV2Subtitle = 'La déesse grecque de la persuasion, et l’outil de slides qui porte son nom';

function publishDiffDecks(peitho: string) {
  const v1 = join(out, 'diff-v1');
  const v2 = join(out, 'diff-v2');
  cpSync(join(root, 'examples', 'demo'), v1, { recursive: true });
  cpSync(join(root, 'examples', 'demo'), v2, { recursive: true });
  const md = readFileSync(join(v1, 'slides.md'), 'utf8')
    .replace(demoV1Subtitle, demoV2Subtitle)
    .replace('leviers, un seul objectif : convaincre', '**Ethos · Pathos · Logos**\n\nleviers, un seul objectif : convaincre')
    .replace('Appuyez sur **C** pour ouvrir la revue et laisser un commentaire', 'Appuyez sur **C** pour ouvrir la revue et laisser un commentaire\n\n**github.com/mmornati/peitho**');
  writeFileSync(join(v2, 'slides.md'), md);
  for (const id of Object.values(diffDecks)) {
    execFileSync(peitho, ['publish', join(v1, 'slides.md'), '--server', reviewServer, '--new', '-m', 'First draft', '--author', 'Marco'], { stdio: 'inherit' });
    execFileSync(peitho, ['publish', join(v2, 'slides.md'), '--server', reviewServer, '--deck', String(id), '-m', 'Apply review', '--author', 'Claude for Marco'], { stdio: 'inherit' });
  }
}

/** Starts "peitho serve" on a fresh data folder and publishes the showcase deck once per browser. */
async function startReviewServer(peitho: string, deck: string) {
  const data = join(out, 'server-data');
  mkdirSync(data, { recursive: true });
  const log = openSync(join(out, 'server.log'), 'w');
  const proc = spawn(peitho, ['serve', '--addr', '127.0.0.1:8799', '--data', data], {
    stdio: ['ignore', log, log],
    env: { ...process.env, PEITHO_WEBHOOKS: `${webhookSink}/hook`, PEITHO_WEBHOOK_SECRET: webhookSecret },
  });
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
  publishDiffDecks(peitho);
  for (let i = 0; i < Object.keys(liveDecks).length; i++) {
    execFileSync(peitho, ['publish', deck, '--server', reviewServer, '--new', '-m', 'e2e'], { stdio: 'inherit' });
  }
  const look = join(out, 'look-v2');
  cpSync(join(root, 'examples', 'demo'), look, { recursive: true });
  writeFileSync(join(look, 'slides.md'), readFileSync(join(look, 'slides.md'), 'utf8').replace(/^theme: .*$/m, 'theme: nyx'));
  for (const id of Object.values(lookDecks)) {
    execFileSync(peitho, ['publish', join(root, 'examples', 'demo', 'slides.md'), '--server', reviewServer, '--new', '-m', 'First draft'], { stdio: 'inherit' });
    execFileSync(peitho, ['publish', join(look, 'slides.md'), '--server', reviewServer, '--deck', String(id), '-m', 'Dark theme'], { stdio: 'inherit' });
  }
  return async () => {
    proc.kill();
  };
}
