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

## DISCOVERIES

The account feed also covers non-inbound traffic. A dedicated account subscription, receiving ZIP and distinct origin narrow eligibility. A ZIP alone cannot establish ownership. Never publish reference or address fields.

## VALIDATION

Local PostgreSQL, race tests, signed carrier fixtures, Slack HTTP fixtures, build, container build, vet and example configuration validation passed. Kit project validation reports 11 existing blocking findings in the primary checkout and this branch.

## OUTCOME

The optional webhook and comparator projection support are implemented. No live account, Slack message, network route or deployment was exercised.

## REPOSITORY MEMORY

The operations reference records enablement, ambiguity handling, retention and rollback. The README links to it.
