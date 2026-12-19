import assert from 'node:assert/strict';
import { test, before, after } from 'node:test';
import { chromium } from 'playwright';
import { observe } from './dashboard.mjs';
import { fixture } from './fixture.mjs';

let browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function read(options) {
  const page = await browser.newPage({ offline: true });
  try {
    page.setDefaultTimeout(1500);
    await page.setContent(fixture(options));
    return await observe(page);
  } finally {
    await page.close();
  }
}

test('discover only active inbound numbers and references, including more than 30', async () => {
  assert.deepEqual(await read({}), [{ tracking_number: '123456789012', references: [] }]);
  assert.deepEqual(await read({ rows: [] }), []);
  const rows = Array.from({ length: 61 }, (_, i) => [String(100000000000 + i), 'In transit', 'SYN-' + i]);
  assert.deepEqual(await read({ rows: [...rows, rows[0]] }),
    rows.map(([tracking_number, , ref]) => ({ tracking_number, references: [ref] })));
});

test('reject partial views, unknown status and conflicting rows', async () => {
  await assert.rejects(read({ count: 2 }));
  await assert.rejects(read({ rows: [['123456789012', 'Unknown']] }));
  await assert.rejects(read({ rows: [['123456789012', 'In transit'], ['123456789012', 'Delivered']] }));
});

test('login only on the FedEx secure origin, stop on a challenge', async () => {
  const { signIn } = await import('./login.mjs');
  const form = '<label>User ID<input></label><input type="password"><button>LOG IN</button>';
  for (const mode of ['success', 'session', 'redirect', 'challenge']) {
    const page = await browser.newPage({ serviceWorkers: 'block' });
    let attempts = 0;
    try {
      await page.route('**/*', async route => {
        const url = new URL(route.request().url());
        if (url.pathname === '/secure-login/en-us/' && mode === 'session') {
          return route.fulfill({ contentType: 'text/html', body: '<script>location.replace("/fedextracking/")</script>' });
        }
        if (url.pathname === '/secure-login/en-us/' && mode === 'redirect') {
          return route.fulfill({ contentType: 'text/html', body: '<script>location.replace("https://example.test/")</script>' });
        }
        if (url.pathname === '/fedextracking/') {
          return route.fulfill({ contentType: 'text/html', body: fixture({ rows: [] }) });
        }
        return route.fulfill({ contentType: 'text/html', body: form +
          '<script>document.querySelector("button").onclick=()=>{console.log("attempt");' +
          (mode === 'challenge' ? 'document.body.innerText="Verify your identity"' : 'location.assign("/fedextracking/")') +
          '}</script>' });
      });
      page.on('console', msg => { if (msg.text() === 'attempt') attempts++; });
      const attempt = signIn(page, 'synthetic', 'fixture');
      if (mode === 'success' || mode === 'session') {
        await attempt;
        assert.deepEqual(await observe(page), []);
      } else if (mode === 'redirect') {
        await assert.rejects(attempt, /Unexpected login/);
        assert.deepEqual(await page.locator('input').evaluateAll(inputs => inputs.map(e => e.value)), ['', '']);
      } else {
        const stopped = assert.rejects(attempt);
        await page.getByText('Verify your identity').waitFor({ timeout: 3000 });
        await page.close();
        await stopped;
      }
      assert.equal(attempts, ['redirect', 'session'].includes(mode) ? 0 : 1);
    } finally {
      await page.close();
    }
  }
});
