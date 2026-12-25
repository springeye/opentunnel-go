// Playwright screenshot capture for the admin console documentation.
// Run from website/screenshot.sh (which provisions the demo stack in
// containers). Expects:
//   ADMIN_BASE - admin console origin (e.g. http://opentunnel-demo-server:9090)
//   API_BASE   - public API origin   (e.g. http://opentunnel-demo-server:8080)
//   OUT_DIR    - output directory    (default /repo/website/static/screenshots)
// All data shown in the screenshots is synthetic (tunnel.example.com,
// admin@example.com); the demo stack is torn down after the run.
import { chromium } from 'playwright';
import { execFileSync } from 'node:child_process';
import { mkdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const ADMIN_BASE = process.env.ADMIN_BASE ?? 'http://opentunnel-demo-server:9090';
const API_BASE = process.env.API_BASE ?? 'http://opentunnel-demo-server:8080';
const OUT_DIR = process.env.OUT_DIR ?? '/repo/website/static/screenshots';
const ADMIN_USER = process.env.ADMIN_USER ?? 'admin';
const ADMIN_PASS = process.env.ADMIN_PASS ?? 'screenshot-demo-password';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// --- seed demo data through the public API -------------------------------

function makeCsr(hostname) {
  // openssl is present in the node:22-bookworm capture container.
  execFileSync(
    'openssl',
    ['req', '-new', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256',
     '-nodes', '-sha256', '-batch',
     '-subj', `/CN=${hostname}`, '-addext', `subjectAltName=DNS:${hostname}`,
     '-keyout', '/tmp/demo-key.pem', '-out', '/tmp/demo-req.pem'],
    { stdio: 'ignore' },
  );
  return readFileSync('/tmp/demo-req.pem', 'utf8');
}

async function seedTunnels() {
  const tunnels = [];
  for (let i = 0; i < 3; i++) {
    const res = await fetch(`${API_BASE}/api/tunnel`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: '{}',
    });
    if (res.status !== 201) {
      throw new Error(`tunnel create failed: ${res.status} ${await res.text()}`);
    }
    const body = await res.json();
    tunnels.push(body);
    console.log(`seeded tunnel ${body.tunnel.hostname} (${body.tunnel.id})`);
  }
  // Bind a CSR for the first two so the list and detail show certificate
  // state and real issuance jobs run through Pebble.
  const bound = [];
  for (const t of tunnels.slice(0, 2)) {
    const csr = makeCsr(t.tunnel.hostname);
    const res = await fetch(`${API_BASE}/api/tunnel/${t.tunnel.id}/certificate`, {
      method: 'POST',
      headers: { 'content-type': 'application/json', authorization: `Bearer ${t.token}` },
      body: JSON.stringify({ csr }),
    });
    if (res.status >= 300) {
      throw new Error(`certificate bind failed: ${res.status} ${await res.text()}`);
    }
    bound.push(t);
    console.log(`bound CSR for ${t.tunnel.hostname}`);
  }
  // Wait until Pebble issuance completes for at least one tunnel.
  const deadline = Date.now() + 120_000;
  let ready = null;
  while (Date.now() < deadline && !ready) {
    for (const t of bound) {
      const res = await fetch(`${API_BASE}/api/tunnel/${t.tunnel.id}/certificate`, {
        headers: { authorization: `Bearer ${t.token}` },
      });
      if (res.status === 200) {
        const info = await res.json();
        if (info.type === 'ready' || info.state === 'ready') { ready = t; break; }
      }
      await sleep(2000);
    }
  }
  if (!ready) console.warn('warning: no certificate reached ready; continuing');
  return { readyId: ready?.tunnel.id ?? tunnels[0].tunnel.id };
}

// --- browser capture -------------------------------------------------------

async function ensureSignedIn(page) {
  await page.goto(`${ADMIN_BASE}/`, { waitUntil: 'networkidle' });
  if (page.url().endsWith('/setup')) {
    // First visit: create the admin account, then leave the wizard alone
    // (the server's ACME configuration comes from container env).
    console.log('setup wizard detected; creating admin account');
    await page.fill('#username', ADMIN_USER);
    await page.fill('#password', ADMIN_PASS);
    await page.fill('#confirm', ADMIN_PASS);
    await page.click('button[type=submit]');
    await page.waitForURL('**/setup/domain');
    await page.goto(`${ADMIN_BASE}/`, { waitUntil: 'networkidle' });
  }
  if (page.url().endsWith('/login')) {
    await page.fill('#username', ADMIN_USER);
    await page.fill('#password', ADMIN_PASS);
    await page.click('button[type=submit]');
    await page.waitForURL(`${ADMIN_BASE}/`);
  }
}

async function shoot(page, name, path) {
  await page.goto(`${ADMIN_BASE}${path}`, { waitUntil: 'networkidle' });
  // Let the last data fetch (pollers, fragments) settle before the frame.
  await sleep(700);
  await page.screenshot({ path: resolve(OUT_DIR, `${name}.png`) });
  console.log(`captured ${name}.png (${path})`);
}

const browser = await chromium.launch({ chromiumSandbox: false, args: ['--no-sandbox'] });
try {
  const context = await browser.newContext({
    viewport: { width: 1280, height: 800 },
    locale: 'en-US',
  });
  // Force the English UI regardless of the container's language default.
  await context.addCookies([{ name: 'admin_lang', value: 'en', url: ADMIN_BASE }]);
  const page = await context.newPage();

  mkdirSync(OUT_DIR, { recursive: true });
  await ensureSignedIn(page);
  const { readyId } = await seedTunnels();

  await shoot(page, 'dashboard', '/');
  await shoot(page, 'tunnels', '/tunnels/new');
  await shoot(page, 'tunnel-detail', `/tunnel/${readyId}`);
  await shoot(page, 'jobs', '/jobs');
  await shoot(page, 'settings', '/settings');
  await shoot(page, 'backups', '/backups');
} finally {
  await browser.close();
}
