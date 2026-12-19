import { createHmac } from 'node:crypto';

async function post(key, port, body) {
  if (Buffer.byteLength(key) < 32 || !Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error('Invalid dashboard relay configuration');
  }
  const signature = createHmac('sha256', key).update(body).digest('hex');
  return fetch('http://127.0.0.1:' + port + '/internal/fedex/dashboard', {
    method: 'POST', redirect: 'error', signal: AbortSignal.timeout(10000),
    headers: { 'Content-Type': 'application/json', 'X-Outpost-Signature': signature }, body
  });
}

export async function reserve(key, port) {
  const response = await post(key, port, 'reserve:' + new Date().toISOString());
  if (response.status === 204) return 0;
  const seconds = Number(response.headers.get('retry-after'));
  if (response.status !== 429 || !Number.isSafeInteger(seconds) || seconds < 1 || seconds > 86400) {
    throw new Error('Dashboard reservation failed');
  }
  return seconds * 1000;
}

export async function deliver(key, port, observedAt, parcels) {
  const response = await post(key, port, JSON.stringify({ observed_at: observedAt, parcels }));
  if (response.status !== 204) throw new Error('Snapshot rejected');
}
