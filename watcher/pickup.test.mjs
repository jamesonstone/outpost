import assert from 'node:assert/strict';
import test from 'node:test';
import { pickupTime } from './pickup.mjs';

const scan = { date: 'Wednesday, 10/28/26', time: '1:56 PM', status: 'Picked up', location: 'Example, NY' };
const zones = { 'EXAMPLE, NY': 'America/New_York' };

test('only an explicit pickup scan establishes shipment time', () => {
  for (const status of ['Label created', 'Delivery estimate', 'On the way', 'Scheduled pickup', 'Delivered']) {
    assert.equal(pickupTime([{ ...scan, status }], zones), undefined);
  }
  assert.equal(pickupTime([scan, scan], zones), '2026-10-28T17:56:00.000Z');
});

test('requires a verified zone for the exact scan location or an explicit offset', () => {
  assert.equal(pickupTime([scan], { 'EXAMPLE, NY': 'UTC' }), '2026-10-28T13:56:00.000Z');
  for (const mapping of [{}, { EXAMPLE: 'America/New_York' }, { 'EXAMPLE, NY': 'bad/zone' }]) {
    assert.equal(pickupTime([scan], mapping), undefined);
  }
  for (const [time, want] of [
    ['12:01 AM +05:45', '2026-10-27T18:16:00.000Z'],
    ['12:01 PM -0700', '2026-10-28T19:01:00.000Z'],
    ['1:56 PM Z', '2026-10-28T13:56:00.000Z'],
    ['1:56 PM -00:00', undefined],
    ['1:56 PM +14:15', undefined],
    ['1:56 PM EST', undefined],
    ['13:56 PM', undefined],
  ]) assert.equal(pickupTime([{ ...scan, time }], zones), want);
});

test('rejects invalid dates, weekday mismatches and DST ambiguity', () => {
  for (const [date, time] of [
    ['Sunday, 11/1/26', '1:56 AM'],
    ['Sunday, 3/8/26', '2:00 AM'],
    ['Thursday, 10/28/26', '1:56 PM'],
    ['Sunday, 2/29/26', '1:56 PM'],
  ]) assert.equal(pickupTime([{ ...scan, date, time }], zones), undefined);
  assert.equal(pickupTime([{ ...scan, date: 'Sunday, 11/1/2026', time: '2:00 AM' }], zones),
    '2026-11-01T07:00:00.000Z');
});

test('conflicting pickups fail without including parcel details', () => {
  assert.throws(() => pickupTime([scan, { ...scan, time: '1:57 PM' }], zones),
    { message: 'Conflicting pickup scans' });
});
