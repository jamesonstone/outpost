import assert from 'node:assert/strict';
import { test, before, after } from 'node:test';
import { chromium } from 'playwright';
import { observe } from './dashboard.mjs';
import { fixture } from './fixture.mjs';

let browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function read(options, zones = { 'TEST, CA': 'America/Los_Angeles' }) {
  const page = await browser.newPage({ offline: true });
  try {
    page.setDefaultTimeout(1500);
    await page.setContent(fixture(options));
    return await observe(page, zones);
  } finally {
    await page.close();
  }
}

test('only moving inbound rows, minimal data and pickup from the same dialog', async () => {
  const base = { tracking_number: '123456789012', references: [], pickup: undefined };
  assert.deepEqual(await read({}), [{ ...base, pickup: '2026-10-28T20:56:00.000Z' }]);
  assert.deepEqual(await read({ ref: 'SYN-1' }, {}), [{ ...base, references: ['SYN-1'] }]);
  assert.deepEqual(await read({ status: 'Estimated delivery' }), [base]);
  assert.deepEqual(await read({ status: 'Delivered' }), []);
  assert.deepEqual(await read({ count: 0 }), []);
});

test('reject partial views and crossed shipment identities', async () => {
  await assert.rejects(read({ count: 2 }));
  await assert.rejects(read({ id: '999999999999' }));
});

test('login only on the FedEx secure origin, stop on a challenge', async () => {
  const { signIn } = await import('./login.mjs');
  const form = '<label>User ID<input></label><input type="password"><button>LOG IN</button>';
  for (const mode of ['success', 'redirect', 'challenge']) {
    const page = await browser.newPage({ serviceWorkers: 'block' });
    let attempts = 0;
    try {
      await page.route('**/*', async route => {
        const url = new URL(route.request().url());
        if (url.pathname === '/secure-login/en-us/' && mode === 'redirect') {
          return route.fulfill({ contentType: 'text/html', body: '<script>location.replace("https://example.test/")</script>' });
        }
        if (url.pathname === '/fedextracking/') {
          return route.fulfill({ contentType: 'text/html', body: fixture({ count: 0 }) });
        }
        return route.fulfill({ contentType: 'text/html', body: form +
          '<script>document.querySelector("button").onclick=()=>{console.log("attempt");' +
          (mode === 'challenge' ? 'document.body.innerText="Verify your identity"' : 'location.assign("/fedextracking/")') +
          '}</script>' });
      });
      page.on('console', msg => { if (msg.text() === 'attempt') attempts++; });
      const attempt = signIn(page, 'synthetic', 'fixture');
      if (mode === 'success') {
        await attempt;
        assert.deepEqual(await observe(page, {}), []);
      } else if (mode === 'redirect') {
        await assert.rejects(attempt, /Unexpected login/);
        assert.deepEqual(await page.locator('input').evaluateAll(inputs => inputs.map(e => e.value)), ['', '']);
      } else {
        const stopped = assert.rejects(attempt);
        await page.getByText('Verify your identity').waitFor({ timeout: 3000 });
        await page.close();
        await stopped;
      }
      assert.equal(attempts, mode === 'redirect' ? 0 : 1);
    } finally {
      await page.close();
    }
  }
});
