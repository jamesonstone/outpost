const active = new Set(['PU', 'IT', 'OD', 'DP', 'AR', 'AF']);
const batchSize = 30;
const week = 7 * 24 * 60 * 60 * 1000;

function requireValid(ok) {
  if (!ok) throw new Error('Incomplete FedEx tracking evidence');
}

async function post(request, path, headers, body) {
  try {
    const response = await request('https://apis.fedex.com' + path, {
      method: 'POST', redirect: 'error', signal: AbortSignal.timeout(10000), headers, body
    });
    if (response.ok) {
      const data = await response.json();
      if (data && !data.errors?.length && !data.error) return data;
    }
  } catch {
    // Discard transport errors, response fragments and credential details.
  }
  throw new Error('FedEx Track request failed');
}

// Date.parse accepts unzoned times and normalizes invalid calendar dates.
function instant(value) {
  const match = /^(\d{4}-\d\d-\d\d)T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(Z|[+-](?:0\d|1[0-3]):[0-5]\d|\+14:00)$/.exec(value);
  if (!match || match[2] === '-00:00') return;
  const day = Date.parse(match[1]);
  if (Number.isFinite(day) && new Date(day).toISOString().startsWith(match[1])) return Date.parse(value);
}

function evidence(result, parcel) {
  const status = result.latestStatusDetail;
  requireValid(status?.code);
  if (!active.has(status.code) || (status.derivedCode && !active.has(status.derivedCode))) return;
  const scans = result.scanEvents ?? [];
  requireValid(Array.isArray(scans));
  const pickups = new Set();
  let latest;
  const now = Date.now();
  for (const scan of scans) {
    requireValid(scan?.eventType);
    if (['DL', 'CA', 'RS'].includes(scan.eventType)) return;
    const at = instant(scan.date);
    if (at > now) return;
    if (at !== undefined && (latest === undefined || at > latest)) latest = at;
    if (scan.eventType === 'PU') pickups.add(at);
  }
  if (pickups.size > 1 || (latest !== undefined && now - latest > week)) return;
  const [pickup] = pickups;
  if (pickup !== undefined) {
    if (now - pickup > week) return;
    parcel.pickup = new Date(pickup).toISOString();
  }
  return parcel;
}

function unique(parcels) {
  const byNumber = new Map();
  for (const { tracking_number: number, references = [] } of parcels) {
    requireValid(typeof number === 'string' && /^\d{12,22}$/.test(number) && Array.isArray(references));
    const row = byNumber.get(number) ?? { tracking_number: number, references: [] };
    for (const ref of references) {
      requireValid(typeof ref === 'string' && ref.trim());
      if (!row.references.includes(ref)) row.references.push(ref);
    }
    byNumber.set(number, row);
  }
  return [...byNumber.values()];
}

// Return a complete snapshot or throw. Never publish earlier batches alone.
export async function track(parcels, { clientId, clientSecret } = {}, request = fetch) {
  const rows = unique(parcels);
  if (!rows.length) return [];
  if (!clientId?.trim() || !clientSecret?.trim()) throw new Error('FedEx Track credentials required');
  const token = await post(request, '/oauth/token', { 'Content-Type': 'application/x-www-form-urlencoded' },
    new URLSearchParams({ grant_type: 'client_credentials', client_id: clientId, client_secret: clientSecret }));
  requireValid(typeof token.access_token === 'string' && token.access_token.trim());
  const output = [];
  for (let i = 0; i < rows.length; i += batchSize) {
    const batch = rows.slice(i, i + batchSize);
    const pending = new Map(batch.map(row => [row.tracking_number, row]));
    const response = await post(request, '/track/v1/trackingnumbers', {
      Authorization: 'Bearer ' + token.access_token, 'Content-Type': 'application/json'
    }, JSON.stringify({
      includeDetailedScans: true,
      trackingInfo: batch.map(row => ({ trackingNumberInfo: { trackingNumber: row.tracking_number } }))
    }));
    const groups = response.output?.completeTrackResults;
    requireValid(Array.isArray(groups) && groups.length === batch.length);
    for (const group of groups) {
      const number = group?.trackingNumber;
      requireValid(pending.has(number) && !group.error && Array.isArray(group.trackResults) && group.trackResults.length === 1);
      const [result] = group.trackResults;
      requireValid(result?.trackingNumberInfo?.trackingNumber === number && !result.error);
      const row = evidence(result, pending.get(number));
      if (row) output.push(row);
      pending.delete(number);
    }
  }
  return output;
}
