// Called by the loopback PostgreSQL and Slack integration test.
import { chromium } from 'playwright';
import { fixture } from './fixture.mjs';
import { track } from './track.mjs';
import { observe } from './dashboard.mjs';
import { deliver, reserve } from './relay.mjs';

const [port, observedAt] = process.argv.slice(2);
const key = 'synthetic-dashboard-integration-key';
const delay = await reserve(key, Number(port));
if (delay > 0) {
  if (delay > 3600000 || delay < 3500000) throw new Error('Unexpected hourly backoff');
  process.exit(0);
}
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ offline: true });
  await page.setContent(fixture());
  const inbound = await observe(page);
  const rows = await track(inbound, { clientId: 'fixture', clientSecret: 'fixture' }, async (url, options) => {
    if (url.endsWith('/oauth/token')) return Response.json({ access_token: 'fixture' });
    const { trackingInfo } = JSON.parse(options.body);
    const { trackingNumber } = trackingInfo[0].trackingNumberInfo;
    const result = { trackingNumberInfo: { trackingNumber }, latestStatusDetail: { code: 'IT' },
      scanEvents: [{ eventType: 'PU', date: observedAt }] };
    return Response.json({ output: { completeTrackResults: [{ trackingNumber, trackResults: [result] }] } });
  });
  const captured = new Date().toISOString();
  await deliver(key, Number(port), captured, rows);
  // Replay the relay delivery without re-reading the dashboard.
  await deliver(key, Number(port), captured, rows);
} finally {
  await browser.close();
}
