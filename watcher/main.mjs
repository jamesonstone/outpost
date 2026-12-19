import { signIn } from './login.mjs';
import { chromium } from 'playwright';
import { setTimeout as sleep } from 'node:timers/promises';
import { dashboardURL, observe } from './dashboard.mjs';
import { deliver } from './relay.mjs';

async function run() {
  const { OUTPOST_DASHBOARD_KEY: key, OUTPOST_FEDEX_USER: user, OUTPOST_FEDEX_PASSWORD: password } = process.env;
  const port = Number(process.env.OUTPOST_DASHBOARD_PORT ?? 8080);
  const seconds = Number(process.env.OUTPOST_DASHBOARD_INTERVAL_SECONDS ?? 0);
  const zones = JSON.parse(process.env.OUTPOST_PICKUP_ZONES ?? '{}');
  if (!user || !password || !key || Buffer.byteLength(key) < 32 ||
      !Number.isInteger(seconds) || (seconds !== 0 && (seconds < 60 || seconds > 600)) ||
      !Number.isInteger(port) || port < 1 || port > 65535 ||
      !zones || Array.isArray(zones) || typeof zones !== 'object') {
    throw new Error('Invalid settings');
  }
  // Never pass the watcher secrets to Chromium or persist browser state.
  const browser = await chromium.launch({ env: { PATH: process.env.PATH, HOME: process.env.HOME } });
  try {
    const page = await browser.newPage({ locale: 'en-US', viewport: { width: 2048, height: 1200 },
      acceptDownloads: false });
    page.setDefaultTimeout(15000);
    await signIn(page, user, password);
    for (;;) {
      if (!page.url().startsWith(dashboardURL)) throw new Error('Session expired');
      const at = new Date().toISOString();
      const parcels = await observe(page, zones);
      if (!page.url().startsWith(dashboardURL)) throw new Error('Unexpected navigation');
      await deliver(key, port, at, parcels);
      console.log('FedEx inbound snapshot accepted. Active parcels:', parcels.length);
      if (!seconds) break;
      await sleep(seconds * 1000);
      await page.goto(dashboardURL, { waitUntil: 'domcontentloaded' });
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
