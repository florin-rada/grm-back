# 0001. Record architecture decisions

- Status: Accepted
- Date: 2026-12-08
- Deciders: project owner

## Context and Problem Statement

`grm-back` is moving from an ad-hoc structure (package `init()` side effects, Keycloak-only auth, per-user runners) to a layered service with teams, cost reporting and alerting. Several agents will implement the work in parallel, so the reasoning behind each structural choice has to be written down where both implementers and reviewers can find it.

## Decision Outcome

Record significant decisions as ADRs in `docs/adr`, using the MADR format, following the conventions in `docs/adr/README.md`. Implementation plans in `docs/plans` cite ADRs instead of repeating their reasoning.

### Consequences

- Good: decisions can be reviewed before code is written, and can be traced afterwards.
- Bad: a small writing overhead for each decision.
