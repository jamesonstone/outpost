# Operations and adapter contracts

## Source projection

Supply a trusted SELECT in an operator-owned file with these columns:

| Column | Contract |
| --- | --- |
| `id` | Stable, unique publication identity; immutable timestamp and identity |
| `environment` | Explicit `production` evidence |
| `tenant`, `order_id` | Authoritative ownership and logical placement identity |
| `partner` | Must match the configured partner |
| `placed_at` | UTC occurrence of the placement or accepted addition |
| `link` | Approved HTTPS link requiring authentication; no credentials or sensitive query values |
| `kind` | `first_placement` for acceptance or `comparator_added` for a later addition |
| `tracking_numbers` | Optional text array of FedEx numbers linked to this placement |
| `traffic` | Explicit `production` classification |
| `origin` | `partner_api` from authoritative creation provenance |
| `tenant_class` | Explicit `production`; tests and synthetic tenants must map to another value |

`examples/projection.sql` and `examples/events.sql` illustrate this contract using
synthetic data. They are not source migrations. Runtime never installs tables or
indexes. Projection authors must join committed acceptance and authoritative
classification/provenance without reading raw requests or unnecessary data.
Unknown classification fails closed and appears in classification exceptions.
Excluded or pre-cutoff rows produce no delivery attempts.

Every page runs in a read-only transaction with a ten-second query bound. Use a
least-privilege reader with restricted column grants. Remote connections require
verified TLS (`sslmode=verify-full`); explicit plaintext is accepted only for
loopback test servers. No credentials appear in config, logs or stored errors.

## Durable reconciliation and delivery

Eligibility starts at an immutable UTC occurrence cutoff, inclusively. This is
not a commit-time cutoff: source occurrence timestamps may precede commit.
Scanning captures a fixed upper occurrence bound, pages by `(placed_at, id)` and
atomically commits pending notifications with each checkpoint. After a complete
sweep it restarts from the activation boundary. This catches transactions that
commit late behind a prior cursor; a permanently advancing timestamp is unsafe.

A full sweep and subsequent dispatch must fit the intended five-minute latency
budget. Source volume, indexing and retention must be measured for the actual
projection. Retention must exceed the supported outage window. Missing or deleted
source evidence cannot be reconstructed. The growing retained activation range
has an increasing scan cost; this first version does not replace a commit-ordered
feed for large workloads.

Delivery identity combines source contract, environment, tenant, order, placement
kind and pinned channel. Re-publications reuse one logical delivery. Changed
payloads create visible conflicts and stop additional sends; an already active
attempt still retains its receipt or ambiguity. Policy and projection hash bind
the state file: changing the source contract, cutoff, partner or channel fails
closed. Source ID must identify one immutable database/environment; do not reuse
it for another database.

Claims use random tokens and a one-minute lease, exceeding the fifteen-second
request timeout. Slack runs outside transactions. Expired claims and lost or
malformed responses are recorded as ambiguous. Coverage-first retry can produce
a duplicate when Slack accepted a message whose receipt was lost. Exactly-once
external delivery is not promised. Transient retries use capped exponential
backoff with jitter and no attempt cap. Retry-After is honored across the pinned
channel and persists across restart. Permanent failures remain inspectable and
require explicit requeue using the original identity.

Placement messages contain only order ID, partner, original placement time and approved
link. Slack syntax is escaped and mentions and unfurls are suppressed. Credentials
are read from `OUTPOST_POSTGRES_DSN` and, only for enabled dispatch,
`OUTPOST_SLACK_TOKEN` at runtime. Never commit them or print source response bodies.

## Operations

Create the state directory with owner-only access on a persistent local volume;
bbolt creates the database with mode 0600 and enforces a single-process lock.
Do not use ephemeral storage or run multiple active instances against a file.
Default config: 500 rows/page, 60 seconds between complete sweeps, dispatch off,
loopback health listener `127.0.0.1:8080`. The listener must stay loopback; a
container health check can run inside its network namespace.

```sh
./tmp/outpost -config /private/outpost.json
# Stop the service before opening state from another command:
./tmp/outpost -config /private/outpost.json -command inspect -limit 100
./tmp/outpost -config /private/outpost.json -command attempts -key DELIVERY_KEY
./tmp/outpost -config /private/outpost.json -command retry -key FAILED_DELIVERY_KEY
./tmp/outpost -config /private/outpost.json -command backup -backup /private/new-backup.db
```

Backups use a consistent bbolt read transaction and never overwrite an existing
file. Test restore into a separate state file. Restoring an older snapshot can
cause duplicates for receipts lost after the snapshot. Identity and attempt
records are retained; automatic pruning is not implemented. Inspection is bounded
to the first 1,000 delivery records; attempts are queried by logical key.

`/healthz` reports process liveness. `/readyz` requires a successful complete sweep
within five minutes. `/metrics` exposes dispatch mode, last sweep age, oldest
pending age, state counts, attempts, ambiguity and classification exceptions,
without order identities. Alert on stale sweeps, growing pending age, failed or
conflicting deliveries, exceptions and unavailable storage. Logs contain only
fixed failure categories. Disable dispatch to stop new sends while retaining
reconciliation and pending state; an already active HTTP attempt may complete.

The Dockerfile builds a nonroot container; it does not publish or deploy it.
Production access, credentials, hosting/storage, backups, source coverage and
retention, audience/channel verification, activation cutoff and change-control
approval must be resolved before enabling delivery. No production activation
configuration is supplied. The license remains undecided.

## Best-effort state and private destinations

Set `new_state_policy` to `from_startup` when historical source events missing
from the ledger must never be rebuilt at startup. Every service run advances the
persisted scan/eligibility floor to the later of its prior floor and startup time,
resets scan progress, and preserves recorded pending deliveries and their retries.
A new or lost ledger, or an old snapshot started again, skips earlier absent
notifications. Inspection/backup do not move the floor. Events unobserved during
downtime and late commits before that floor are intentionally missed. There is
no automatic snapshot restore. Omit the field to retain original reconciliation
from the configured activation cutoff. Switching policy on a ledger is rejected.

## Slack audience policies

For a private audience, set `workspace_id` and `allowed_user_ids` together. An
omitted `audience_policy` uses the existing private guard when these fields are
present; `private_allowlist` selects it explicitly and requires both fields. The
bot must have `chat:write` and `groups:read`, and be invited only to the pinned
private channel. Do not grant `chat:write.public`. Before every post, Outpost
verifies the token's workspace/bot identity, private/unshared/nongeneral/non-DM
channel flags, and all paginated membership. Only configured users plus the
authenticated bot may be present. Incomplete or rejected verification prevents
posting. A rejected check pauses the running dispatcher, makes readiness fail,
and exposes `outpost_safety_paused=1`; logs identify the pause without order data.
Inspect membership, resolve the condition, explicitly retry any guard-failed
record, and restart to resume. Slack does not provide an atomic membership-
conditional post, so administrators must also control channel membership.

To send into a public workspace channel, set `audience_policy` to
`workspace_public`, pin `workspace_id` and `channel`, and omit `allowed_user_ids`
(or use an empty array). Nonempty allowed users conflict with this policy and
configuration validation rejects them. A public channel is discoverable and
readable by workspace members; its audience is deliberately broader than a
private allowlist. This setting does not create or convert a channel.

The bot needs `chat:write` plus `channels:read`, and must already be a member of
that exact channel. Do not grant `chat:write.public`. Each attempt verifies the
bot's workspace, exact channel ID, joined membership, and public/nonarchived/
nongeneral/non-DM status. Shared, externally shared, organization-shared, and
pending-sharing channels are rejected. The channel context and sole shared-team
ID must match the pinned workspace. Missing safety metadata prevents posting.
Public mode does not enumerate or restrict human members. Guard failures pause
dispatch as above. Control channel sharing between verification and posting.
The message renderer still escapes broadcast markup and disables mention parsing.

When all audience fields are omitted, legacy configurations keep their existing
unguarded channel-ID behavior. Use an explicit policy for new deployments.
Audience selection alone never enables dispatch or changes an existing deployment.

`-command status` reports state counts and effective activation. Metrics also
expose `outpost_effective_activation_timestamp_seconds`. Configure external alerts
on destination guard rejection/paused dispatch and stale reconciliation.

For minimal container images, `-command healthcheck -config CONFIG` checks the
loopback liveness endpoint with a three-second timeout and does not open state.
The service emits a structured `outpost_health` counts/ages heartbeat once per
minute to stdout for external log-based monitoring; it includes no event IDs,
payloads, tokens or source responses.

## Order follow-ups

Emit each accepted comparator addition with its own stable update ID and
occurrence time. Require the same production and original placement evidence
as for initial alerts. Omit removals, initial participants, names and specimen
data. Outpost keys additions by update ID within the order. It waits for a
pending placement and uses its Slack receipt for the thread. If the placement
predates activation or lacks a usable receipt, the comparator alert stands
alone with the order ID and link. A projection cannot inject parcel alerts.

### Advanced Tracking watcher

This optional process reads the US English [Advanced Tracking dashboard](https://www.fedex.com/en-us/tracking/advanced.html).
It discovers moving shipments with the inbound filter. It uses the
[Basic Integrated Visibility API](https://developer.fedex.com/api/en-us/catalog/track/docs.html)
for status and detailed scans. No paid subscription is required for this
workflow. It makes no
shipment, subscription, notification or account changes. Confirm FedEx
authorization for automated reads and internal alerts before use. Review
[sections 2 and 25 of the US terms](https://www.fedex.com/en-us/terms-of-use.html).
Use a dedicated login scoped to the intended receiving facility. A dashboard
can combine multiple accounts and addresses. Verify the scope before enabling
dispatch. The watcher cannot discover parcels that the dashboard omits.

1. Configure a guarded Slack audience approved for tracking links. Set
   `fedex_dashboard` to true and omit `fedex_postal_code`. Dashboard mode
   is off by default and excludes the webhook. Use a distinct source ID per
   facility. A policy change requires a fresh ledger and approved cutoff.
   Preserve the prior state for rollback. Orders without a placement receipt
   in this ledger cannot receive tracking replies.
2. Run Outpost and the watcher in the same trusted network namespace.
   Bind Outpost to IPv4 loopback. Give both processes a dedicated random
   `OUTPOST_DASHBOARD_KEY` of at least 32 bytes through a secret manager.
   Give only the watcher `OUTPOST_FEDEX_USER` and `OUTPOST_FEDEX_PASSWORD`
   for the browser. Supply separate approved production Basic Track
   credentials as `OUTPOST_FEDEX_CLIENT_ID` and `OUTPOST_FEDEX_CLIENT_SECRET`.
   Missing credentials stop startup. Never reuse the dashboard login for OAuth.
   Keep database and Slack credentials out of the watcher. Never expose the
   internal listener publicly. Disable body logging and browser tracing.
3. Set `OUTPOST_DASHBOARD_PORT` on the watcher if the listener uses a port
   other than 8080. The watcher sends a signed snapshot to
   `/internal/fedex/dashboard` over loopback. Keep both clocks synchronized.
   Only tracking numbers, references and pickup timestamps cross the relay
   along with the capture time. Outpost hashes the reference values.
4. Verify that the API returns the same tracking number, active status and
   detailed scan history. Only an actual pickup event (`PU`) with a known
   UTC offset supports timing. Label creation, dashboard times and delivery
   estimates cannot establish pickup. A missing pickup still permits a unique
   tracking or order reference match. Contradictory pickups, future scans,
   terminal events and pickup dates older than seven days suppress suggestions.
5. Build the watcher with `docker build -t outpost-watcher watcher`. For local
   use, install Node.js 22 or later and run these commands from `watcher/`.
   Inject the secrets only when starting the watcher.

   ```sh
   npm ci
   npx playwright install --with-deps chromium --only-shell
   npm start
   ```

   Start one long-running watcher per account. It scans immediately if
   eligible and then once per hour. Outpost reserves each attempt in the
   ledger before the browser contacts FedEx. Failed attempts count. Restarts
   and watchers sharing the same ledger wait for the remaining interval.
   A new ledger has no prior reservation. Avoid overlapping deployments
   and wait an hour after the last scan when replacing a ledger.

   The watcher closes the page between scans and reuses the session in
   memory. It deduplicates active numbers and skips OAuth and tracking calls
   on empty cycles. Otherwise it requests one token and sends one detailed
   lookup per batch of at most 30 numbers. No immediate retries occur.
   A failed batch discards the cycle. Check logs for incomplete cycles.
   The watcher tries again next hour. A browser sign-in challenge or failure
   to reserve the next scan stops the watcher. Investigate before restarting.
   The hourly limit is fixed. Remove any previous
   `OUTPOST_DASHBOARD_INTERVAL_SECONDS` setting. Order sweeps and Slack
   retries do not contact FedEx.
6. Verify a complete scan with isolated state and dispatch off. Compare active
   counts and pickup evidence with the approved account. Monitor the watcher
   exit status separately from Outpost health. Dispatch off still queues
   messages. Never reuse the test ledger for live delivery. To roll back,
   stop the watcher and restore the previous config, binary and ledger.

The dashboard needs the tracking number, status and reference columns visible.
The watcher requires complete coverage of the filtered grid and a unique
API result for every requested number. A missing row, conflicting duplicate,
changed count or more than 500 rows prevents submission. An explicit empty inbound
view clears prior observations. Snapshots over five minutes old are rejected.
An accepted snapshot is valid only until the next hourly scan is due.
A failed refresh cannot extend its life. Pending replies wait for fresh
evidence and a complete order sweep. A removed parcel cannot be claimed. One tracking number can generate at most one logical
suggestion per ledger, even if a later order becomes a candidate. Recycled
numbers can therefore be suppressed.

### Account webhook

1. Use a dedicated [FedEx Advanced Integrated Visibility account subscription](https://developer.fedex.com/api/en-us/catalog/shipment-visibility-webhook/docs.html).
   Select pickup and transit scans, scan history, party postal codes and
   package identifiers. Use one account scope and receiving facility per
   source ID. Confirm the audience can see tracking numbers and links.
2. Configure a guarded Slack workspace and set `fedex_postal_code` to the
   five-digit US receiving ZIP. Omission disables the route. Provide the
   dedicated 26–100 character security token as `OUTPOST_FEDEX_TOKEN`.
   Never use a portal password. The ZIP and query bind the ledger. Preserve
   the old state and use a fresh path and approved future cutoff for changes.
3. Route only HTTPS POST requests for `/fedex/inbound` through the approved
   TLS proxy to the loopback listener. Keep health and metrics private.
   Preserve the original bytes and `fdx-signature`. Disable body logging.
   Outpost checks [FedEx HMAC-SHA256](https://developer.fedex.com/api/en-us/catalog/shipment-visibility-webhook/docs/introduction/business-rules-and-best-practices.html)
   and limits the body to 1 MiB. An invalid signature returns 401. A storage
   failure returns 503. Irrelevant signed notifications return 200.
4. Verify with isolated fixtures before activation. Disabled dispatch still
   queues eligible messages. Keep test projects and state separate. To roll
   back, stop the subscription and restore the prior binary, query and ledger.

A known distinct origin and a matching destination ZIP suggest inbound
traffic. Same-ZIP shipments, missing pickup evidence, delivered scans and
pickups outside the activation floor or older than seven days are ignored.
ZIP filtering cannot distinguish facilities in the same ZIP. Use a dedicated
feed. The ledger stores the tracking number, pickup time and normalized
reference hashes. Raw contact and reference text are discarded.

### Matching and delivery

At the end of each full sweep, compare each parcel to eligible placements.
A unique tracking number or trimmed, case-insensitive order ID reference
takes priority. Conflicting numbers, multiple references and unresolved
references suppress suggestions. With no reference or tracking match, require
exactly one placement in the 24 hours up to and including pickup and no
different tracking number on it. Only a delivered, conflict-free placement
can receive a suggestion. Late commits can change the available evidence.

A suggestion contains an unconfirmed FedEx link. Only the original placement
thread can receive it. Timing-only replies explicitly identify the inference.
Verify the match before use. Outpost never changes the order. Unmatched parcels can gain
evidence during later sweeps. Webhook observations expire after seven days.
A committed suggestion consumes the parcel even if Slack needs a retry.
The delivery ledger retains the alert and tracking number under its existing
backup and retention policy. Treat state and inspection output as sensitive.
