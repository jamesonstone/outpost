import { createHmac } from 'node:crypto';

export async function deliver(key, port, observedAt, parcels) {
  if (Buffer.byteLength(key) < 32 || !Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error('Invalid dashboard relay configuration');
  }
  const body = JSON.stringify({ observed_at: observedAt, parcels });
  const signature = createHmac('sha256', key).update(body).digest('hex');
  const response = await fetch('http://127.0.0.1:' + port + '/internal/fedex/dashboard', {
    method: 'POST', redirect: 'error', signal: AbortSignal.timeout(10000),
    headers: { 'Content-Type': 'application/json', 'X-Outpost-Signature': signature }, body
  });
  if (response.status !== 204) throw new Error('Snapshot rejected');
}
