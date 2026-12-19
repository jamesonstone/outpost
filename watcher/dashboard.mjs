export const dashboardURL = 'https://www.fedex.com/fedextracking/';
const moving = new Set(['on the way', 'in transit', 'out for delivery', 'picked up', 'we have your package']);
const inactive = new Set(['delivered', 'label created', 'cancelled', 'canceled', 'returned to shipper']);

function check(ok) {
  if (!ok) throw new Error('Dashboard evidence incomplete');
}

function reading(text) {
  const match = text.trim().match(/^(\d+)\s+INBOUND\s*:\s*(\d+)\s+(active|inactive)$/i);
  check(match && match[1] === match[2] && Number(match[1]) <= 500);
  return { count: Number(match[1]), active: match[3] === 'active' };
}

// The grid virtualizes larger lists. Read consecutive row indices, scroll
// only within the grid and reject gaps or changes in overlapping windows.
async function rows(page, count) {
  const grid = page.locator('[role=row][row-index]').filter({ has: page.locator('[col-id=trkNbr] a') });
  if (!count) {
    await page.getByText('No tracking results found', { exact: true }).waitFor();
    check(await grid.count() === 0);
    return [];
  }
  await grid.first().waitFor();
  const collected = [];
  while (collected.length < count) {
    const next = collected.length;
    const target = page.locator('[role=row][row-index="' + next + '"] [col-id=trkNbr] a');
    await target.waitFor({ state: 'attached' });
    const window = await grid.evaluateAll(items => items.map(row => {
      const cell = col => row.querySelector('[col-id=' + col + ']')?.innerText.trim();
      return { index: Number(row.getAttribute('row-index')), number: cell('trkNbr'),
        status: cell('status'), reference: cell('ref') };
    }));
    for (const row of window.sort((a, b) => a.index - b.index)) {
      check(row.index >= 0 && row.index <= collected.length && row.index < count);
      check(/^\d{12,22}$/.test(row.number) && row.status && typeof row.reference === 'string');
      if (row.index === collected.length) collected.push(row);
      else check(JSON.stringify(row) === JSON.stringify(collected[row.index]));
    }
    check(collected.length > next);
    if (collected.length < count) {
      const last = collected.length - 1;
      await page.locator('[role=row][row-index="' + last + '"] [col-id=trkNbr] a')
        .evaluate(link => link.scrollIntoView({ block: 'start' }));
    }
  }
  return collected;
}

export async function observe(page) {
  const tile = page.locator('[id=dashboardTile]').filter({ hasText: /INBOUND/i });
  await tile.waitFor();
  if (!reading(await tile.innerText()).active) await tile.click();
  await tile.filter({ hasText: /\bactive\s*$/ }).waitFor();
  await page.getByRole('button', { name: 'Inbound', exact: true }).waitFor();
  const { count } = reading(await tile.innerText());
  const unique = new Map();
  for (const row of await rows(page, count)) {
    const status = row.status.toLowerCase();
    check(moving.has(status) || inactive.has(status));
    const ref = row.reference.replace(/^Reference(?:\s*:\s*|\s+|$)/i, '').trim();
    const prior = unique.get(row.number);
    check(!prior || (prior.status === status && prior.ref === ref));
    unique.set(row.number, { status, ref });
  }
  const end = reading(await tile.innerText());
  check(end.active && end.count === count);
  return Array.from(unique, ([tracking_number, { status, ref }]) =>
    moving.has(status) ? { tracking_number, references: ref ? [ref] : [] } : null).filter(Boolean);
}
