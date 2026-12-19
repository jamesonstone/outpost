import { pickupTime } from './pickup.mjs';

export const dashboardURL = 'https://www.fedex.com/fedextracking/';
const moving = new Set(['on the way', 'in transit', 'out for delivery', 'picked up', 'we have your package']);
const gridRows = '[role="row"][row-index]';

function check(ok) {
  if (!ok) throw new Error('Dashboard evidence incomplete');
}

function reading(text) {
  const match = text.trim().match(/^(\d+)\s+INBOUND\s*:\s*(\d+)\s+(active|inactive)$/i);
  check(match && match[1] === match[2] && Number(match[1]) <= 500);
  return { count: Number(match[1]), active: match[3] === 'active' };
}

async function rows(page, count) {
  const grid = page.locator(gridRows).filter({ has: page.locator('[col-id=trkNbr] a') });
  if (!count) {
    await page.getByText('No tracking results found', { exact: true }).waitFor();
  } else {
    await grid.nth(count - 1).waitFor();
  }
  // Reject truncated, virtualized and partially loaded views. Never send a
  // partial list as a replacement for a complete snapshot.
  const data = await grid.evaluateAll(items => items.map(row => {
    const cell = col => row.querySelector('[col-id=' + col + ']')?.innerText.trim();
    return { number: cell('trkNbr'), status: cell('status'), reference: cell('ref') };
  }));
  check(data.length === count && new Set(data.map(r => r.number)).size === count);
  for (const row of data) {
    check(/^\d{12,22}$/.test(row.number) && row.status && typeof row.reference === 'string');
  }
  return data;
}

async function history(page, number) {
  await page.locator(gridRows + ' [col-id=trkNbr] a').filter({ hasText: new RegExp('^\\s*' + number + '\\s*$') }).click();
  const dialog = page.getByRole('dialog');
  const id = dialog.locator('#shipmentIdentifier');
  check((await id.innerText()).trim() === number);
  await dialog.getByRole('heading', { name: 'Travel history', exact: true }).waitFor();
  const events = dialog.locator('.travel-history__scan-event');
  await events.first().waitFor();
  const scans = await events.evaluateAll(items => items.map(item => {
    const [time, status, location] = Array.from(item.children, el => el.innerText.trim());
    return { date: item.closest('tr')?.children[0]?.innerText.trim(), time, status, location };
  }));
  check(scans.every(s => s.date && s.time && s.status));
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await dialog.waitFor({ state: 'hidden' });
  return scans;
}

export async function observe(page, zones) {
  const tile = page.locator('[id=dashboardTile]').filter({ hasText: /INBOUND/i });
  await tile.waitFor();
  if (!reading(await tile.innerText()).active) await tile.click();
  await tile.filter({ hasText: /\bactive\s*$/ }).waitFor();
  await page.getByRole('button', { name: 'Inbound', exact: true }).waitFor();
  const { count } = reading(await tile.innerText());
  const initial = await rows(page, count);
  const parcels = [];
  for (const row of initial) {
    if (!moving.has(row.status.toLowerCase())) continue;
    const scans = await history(page, row.number);
    if (scans.some(s => /^(delivered|returned to shipper|cancelled|canceled)\b/i.test(s.status))) continue;
    const ref = row.reference.replace(/^Reference(?:\s*:\s*|\s+|$)/i, '').trim();
    parcels.push({
      tracking_number: row.number,
      references: ref ? [ref] : [],
      pickup: pickupTime(scans, zones)
    });
  }
  const end = reading(await tile.innerText());
  check(end.active && end.count === count);
  check(JSON.stringify(await rows(page, count)) === JSON.stringify(initial));
  return parcels;
}
