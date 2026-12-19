import { signIn } from './login.mjs';
import { chromium } from 'playwright';
import { setTimeout as sleep } from 'node:timers/promises';
import { dashboardURL, observe } from './dashboard.mjs';
import { track } from './track.mjs';
import { deliver, reserve } from './relay.mjs';

async function run() {
  const { OUTPOST_DASHBOARD_KEY: key, OUTPOST_FEDEX_USER: user, OUTPOST_FEDEX_PASSWORD: password } = process.env;
  const port = Number(process.env.OUTPOST_DASHBOARD_PORT ?? 8080);
  const api = { clientId: process.env.OUTPOST_FEDEX_CLIENT_ID, clientSecret: process.env.OUTPOST_FEDEX_CLIENT_SECRET };
  if (!api.clientId?.trim() || !api.clientSecret?.trim() || api.clientId === user || api.clientSecret === password) {
    console.error('Separate FedEx Basic Track API credentials required.');
    process.exitCode = 1;
    return;
  }
  if (!user || !password || !key || Buffer.byteLength(key) < 32 ||
      !Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error('Invalid settings');
  }
  // Never pass the watcher secrets to Chromium or persist browser state.
  const browser = await chromium.launch({ env: { PATH: process.env.PATH, HOME: process.env.HOME } });
  try {
    const context = await browser.newContext({ serviceWorkers: 'block', locale: 'en-US', viewport: { width: 2048, height: 1200 },
      acceptDownloads: false });
    context.setDefaultTimeout(15000);
    for (;;) {
      // Only the loopback relay is queried while the hourly limit applies.
      const delay = await reserve(key, port);
      if (delay) {
        await sleep(delay);
        continue;
      }
      const page = await context.newPage();
      await signIn(page, user, password);
      if (!page.url().startsWith(dashboardURL)) throw new Error('Session expired');
      const at = new Date().toISOString();
      try {
        const inbound = await observe(page);
        if (!page.url().startsWith(dashboardURL)) throw new Error('Unexpected navigation');
        // Prevent background dashboard refreshes between hourly scans.
        await page.close();
        const parcels = await track(inbound, api);
        await deliver(key, port, at, parcels);
        console.log('FedEx inbound snapshot accepted. Active parcels:', parcels.length);
      } catch {
        // The next reservation remains locked until the next hour. Never
        // submit partial results, repeat a batch or log private error details.
        console.error('Incomplete FedEx cycle. Check dashboard, Basic Track access and relay. Retrying next hour.');
      } finally {
        if (!page.isClosed()) await page.close();
      }
    }
  } finally {
    await browser.close();
  }
}

run().catch(() => {
  // Browser errors can contain private page text and request URLs.
  console.error('FedEx watcher stopped. Check configuration, sign-in, dashboard layout and local relay.');
  process.exitCode = 1;
});
