const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

// Search modern UTC offsets in quarter-hour steps. A clock change can give
// the same local minute two UTC instants, or none. Require exactly one.
function zonedInstant(local, zone) {
  if (typeof zone !== 'string' || (zone !== 'UTC' && !zone.includes('/'))) return;
  let formatter;
  try {
    formatter = new Intl.DateTimeFormat('en-US', {
      timeZone: zone, year: 'numeric', month: 'numeric', day: 'numeric',
      hour: 'numeric', minute: 'numeric', hourCycle: 'h23',
    });
  } catch {
    return;
  }
  let result;
  for (let offset = -720; offset <= 840; offset += 15) {
    const instant = local - offset * 60000;
    const parts = Object.fromEntries(formatter.formatToParts(instant).map(p => [p.type, p.value]));
    if (Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute) !== local) continue;
    if (result !== undefined) return;
    result = instant;
  }
  return result;
}

function scanTime(scan, zones) {
  const date = /^(\w+), (\d{1,2})\/(\d{1,2})\/((?:20)?\d{2})$/.exec(scan.date?.trim());
  const clock = /^(0?[1-9]|1[012]):([0-5]\d) (AM|PM)(?: (Z|[+-]\d{2}:?[0-5]\d))?$/.exec(scan.time?.trim());
  if (!date || !clock) return;
  const [, weekday, month, day, year] = date;
  const [, hour, minute, period, offset] = clock;
  const local = Date.UTC(2000 + Number(year.slice(-2)), month - 1, day,
    Number(hour) % 12 + (period === 'PM' ? 12 : 0), minute);
  const d = new Date(local);
  if (d.getUTCMonth() + 1 !== Number(month) || d.getUTCDate() !== Number(day) ||
      weekdays[d.getUTCDay()] !== weekday) return;

  if (!offset) {
    const key = scan.location?.trim().toUpperCase();
    if (key && Object.hasOwn(zones, key)) return zonedInstant(local, zones[key]);
    return;
  }
  if (offset === 'Z') return local;
  const minutes = Number(offset.slice(1, 3)) * 60 + Number(offset.slice(-2));
  if (minutes > 840 || (offset[0] === '-' && minutes === 0)) return;
  return local - (offset[0] === '-' ? -minutes : minutes) * 60000;
}

export function pickupTime(scans, zones = {}) {
  const pickups = scans.filter(scan => scan.status?.trim().toLowerCase() === 'picked up');
  const times = new Set(pickups.map(scan => scanTime(scan, zones)));
  if (times.size > 1) throw new Error('Conflicting pickup scans');
  const [instant] = times;
  if (instant !== undefined) return new Date(instant).toISOString();
}
