---
kit_metadata_version: 1
artifact: "spec"
workflow_version: 3
phase: "implement"
feature:
  id: "0006"
  slug: "fedex-email-intake"
  dir: "0006-fedex-email-intake"
---
# SPEC

## PURPOSE

Discover inbound FedEx parcels from existing notices and suggest a possible
order in its original Slack thread.

## CONTEXT

The account webhook requires a separate subscription. A trusted provider
route can deliver existing notices without public ingress or inbox access.

## REQUIREMENTS

Authenticate the route. Keep message bodies and addresses out of state and
Slack. Reject conflicting evidence. Preserve comparator alerts and audience
checks. Deduplicate by tracking number across retries and restarts.

## ACCEPTED PLAN

Deliver the original notice and provider receipt time over signed loopback.
Parse bounded plain text and HTML. Reconcile observations after a full scan.
Use a unique tracking or order reference match first. Allow timing alone
only for one eligible order in the 24 hours preceding explicit pickup.

## DECISIONS

The provider verifies sender, direction and facility. Receipt time bounds
retention and replay. It cannot establish shipment time. Keep the existing
webhook available as a separate configuration.

## DISCOVERIES

A tracking link and delivery estimate can appear without a pickup scan.
A projection without tracking numbers needs other evidence to suggest a link.

## VALIDATION

Run make integration against isolated PostgreSQL. Exercise signed delivery,
MIME alternatives, conflicting evidence, duplicate intake, restart, retry,
comparator alerts and unconfirmed replies through a Slack fixture.

## OUTCOME

Email intake is opt-in. Live coverage requires an approved routing rule and
comparison to notices received by staff before activation.

## REPOSITORY MEMORY

Keep mailbox routing and real notices outside the repository. See the
[operations guide](../../references/operations.md#trusted-email-route).
