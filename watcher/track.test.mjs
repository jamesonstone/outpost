import assert from 'node:assert/strict';
import { test } from 'node:test';
import { track } from './track.mjs';

const credentials = { clientId: 'fixture-id', clientSecret: 'fixture-secret' };
const rows = Array.from({ length: 61 }, (_, i) => ({
  tracking_number: String(i).padStart(12, '0'), references: ['SYN-' + i]
}));
const pickup = new Date(Date.now() - 3600000).toISOString();

function fixture(change = () => {}) {
  const calls = [];
  async function request(url, options) {
    calls.push({ url, options });
    if (url.endsWith('/oauth/token')) return Response.json({ access_token: 'fixture-access' });
    const { trackingInfo } = JSON.parse(options.body);
    const groups = trackingInfo.map(({ trackingNumberInfo }) => ({
      trackingNumber: trackingNumberInfo.trackingNumber,
      trackResults: [{
        trackingNumberInfo, latestStatusDetail: { code: 'IT' },
        scanEvents: [{ eventType: 'PU', date: pickup }],
        recipientInformation: { name: 'private' }
      }]
    })).reverse();
    change(groups, calls.length);
    return Response.json({ output: { completeTrackResults: groups } });
  }
  return { calls, request };
}

test('one OAuth request, deduplicated detailed batches, reordered results, minimal payload', async () => {
  const { calls, request } = fixture();
  const got = await track([rows[0], ...rows, rows[30]], credentials, request);
  assert.deepEqual(got.sort((a, b) => a.tracking_number.localeCompare(b.tracking_number)),
    rows.map(row => ({ ...row, pickup })));
  const [token, ...batches] = calls;
  assert.equal(token.url, 'https://apis.fedex.com/oauth/token');
  assert.deepEqual(Object.fromEntries(token.options.body), {
    grant_type: 'client_credentials', client_id: credentials.clientId, client_secret: credentials.clientSecret
  });
  assert.deepEqual(batches.map(c => JSON.parse(c.options.body).trackingInfo.length), [30, 30, 1]);
  for (const { url, options } of batches) {
    assert.equal(url, 'https://apis.fedex.com/track/v1/trackingnumbers');
    assert.equal(options.headers.Authorization, 'Bearer fixture-access');
    assert.equal(JSON.parse(options.body).includeDetailedScans, true);
    assert.equal(options.redirect, 'error');
    assert.doesNotMatch(options.body, /SYN|secret|private/);
  }
});

test('empty batches do no work and missing credentials block all requests', async () => {
  const { calls, request } = fixture();
  assert.deepEqual(await track([], {}, request), []);
  await assert.rejects(track(rows, {}, request), /credentials required/);
  assert.equal(calls.length, 0);
});

test('only reliable pickup scans support timing and stale or contradictory parcels are suppressed', async () => {
  const { request } = fixture(groups => {
    const results = groups.reverse().map(g => g.trackResults[0]);
    results[0].scanEvents[0].date = pickup.slice(0, -1);
    results[1].scanEvents = [{ eventType: 'IT', date: pickup }];
    results[2].latestStatusDetail.code = 'DL';
    results[3].latestStatusDetail.code = 'CA';
    results[4].scanEvents.push({ eventType: 'DL' });
    results[5].scanEvents.push({ eventType: 'PU', date: new Date(Date.now() - 5000).toISOString() });
    results[6].scanEvents[0].date = new Date(Date.now() + 3600000).toISOString();
    results[7].scanEvents[0].date = new Date(Date.now() - 8 * 86400000).toISOString();
    results[8].latestStatusDetail.code = 'OC';
    results[9].scanEvents[0].date = pickup.replace('Z', '-00:00');
    results[10].latestStatusDetail.derivedCode = 'DL';
    results[11].scanEvents = [{ eventType: 'IT', date: new Date(Date.now() - 8 * 86400000).toISOString() }];
  });
  const input = rows.slice(0, 12);
  assert.deepEqual(await track(input, credentials, request), [rows[0], rows[1], rows[9]]);
});

test('incomplete results and cross-shipment identities never publish a partial cycle', async () => {
  for (const corrupt of [
    groups => groups.pop(),
    groups => { groups[0] = groups[1]; },
    groups => { groups[0].trackResults[0].trackingNumberInfo.trackingNumber = '999999999999'; },
    groups => { groups[0].trackResults.push(groups[0].trackResults[0]); },
    groups => { groups[0].trackResults[0].error = { message: 'private' }; },
    groups => { delete groups[0].trackResults[0].latestStatusDetail; }
  ]) {
    const { calls, request } = fixture((groups, i) => { if (i === 3) corrupt(groups); });
    await assert.rejects(track(rows, credentials, request), /Incomplete FedEx tracking evidence/);
    assert.equal(calls.length, 3);
  }
});

test('no immediate retries or sensitive transport errors', async () => {
  for (const failure of [
    () => { throw new Error('private details'); },
    () => new Response('private details', { status: 429 }),
    () => Response.json({ errors: [{ message: 'private details' }] })
  ]) {
    let attempts = 0;
    await assert.rejects(track(rows, credentials, async () => {
      attempts++;
      return failure();
    }), { message: 'FedEx Track request failed' });
    assert.equal(attempts, 1);
  }
});
