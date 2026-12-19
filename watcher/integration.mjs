// Called by the loopback PostgreSQL and Slack integration test.
import { chromium } from 'playwright';
import { fixture } from './fixture.mjs';
import { observe } from './dashboard.mjs';
import { deliver } from './relay.mjs';

const [port, observedAt] = process.argv.slice(2);
const at = new Date(observedAt);
const date = at.toLocaleDateString('en-US', { timeZone: 'UTC', weekday: 'long',
  month: 'numeric', day: 'numeric', year: '2-digit' });
const time = at.toLocaleTimeString('en-US', { timeZone: 'UTC', hour: 'numeric', minute: '2-digit' });
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ offline: true });
  await page.setContent(fixture({ date, time }));
  const rows = await observe(page, { 'TEST, CA': 'UTC' });
  await deliver('synthetic-dashboard-integration-key', Number(port), observedAt, rows);
} finally {
  await browser.close();
}
