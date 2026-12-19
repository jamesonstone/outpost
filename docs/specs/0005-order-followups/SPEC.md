---
kit_metadata_version: 1
artifact: "spec"
workflow_version: 3
phase: "implement"
feature:
  id: "0005"
  slug: "order-followups"
  dir: "0005-order-followups"
---
# Order follow-ups

## PURPOSE

Notify operators when an existing order gains a comparator and surface possible inbound parcels without asserting ownership.

## CONTEXT

A new comparator can arrive long after placement. An account notification can precede the order scan, and a placement can lack shipment details.

## REQUIREMENTS

Preserve activation, provenance, audience checks and placement identity. Deliver distinct additions once per logical update. Permit timing inference only for a single eligible order within 24 hours of pickup. Require human verification for every suggested match.

## ACCEPTED PLAN

Keep deployment SQL private. Extend the read-only projection with an addition kind and optional tracking evidence. Authenticate signed account notifications, persist minimal observations and reconcile after complete sweeps. Use the original Slack receipt to thread replies.

## DECISIONS

A comparator uses its occurrence time and stable update ID. It can stand alone for an older order. Tracking evidence is mutable and excluded from placement hashing. Parcel alerts require a delivered parent. A known reference or tracking match takes precedence over the preceding 24 hours. Reject contradictory evidence. Keep observations for seven days to admit late evidence while limiting stale associations.

The optional dashboard watcher uses a separate browser process with no
database or Slack credentials. Reserve each scan attempt in the ledger
before contacting the carrier. Limit starts to one per hour across restarts.
Close the dashboard between scans to prevent background refreshes.
Use Basic Track once per hourly cycle for unique active numbers, in batches
of at most 30. Skip empty batches. Discard failed cycles and expire previous
evidence at the next hourly boundary. Accept complete signed inbound snapshots
over loopback. Retire missing parcels and require fresh evidence before
dispatch. Require an original placement receipt at claim time and a valid
thread timestamp at send time. Persist the match basis across retries so
timing-only suggestions say that the match was inferred from timing.

## DISCOVERIES

The account feed also covers non-inbound traffic. A dedicated account subscription, receiving ZIP and distinct origin narrow eligibility. A ZIP alone cannot establish ownership. Never publish reference or address fields.

Dashboard pickup times can lack an offset. Use only actual pickup scans
with a known offset from the API. A unique
reference or tracking number can still match without a pickup timestamp.

## VALIDATION

Local PostgreSQL, race tests, signed carrier fixtures, Slack HTTP fixtures, build, container build, vet and example configuration validation passed. Kit project validation reports 11 existing blocking findings in the primary checkout and this branch.

The synthetic dashboard, Basic Track fixture, signed loopback relay, PostgreSQL and Slack fixture
passed together with duplicate observations and comparator updates.

## OUTCOME

The dashboard watcher and account webhook are separate opt-in sources. Dashboard access and matching require independent operational verification before activation.

## REPOSITORY MEMORY

The operations reference records enablement, ambiguity handling, retention and rollback. The README links to it.
