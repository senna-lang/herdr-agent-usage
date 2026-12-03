---
name: verify-rate-limit-toast
description: Recheck the direct statusLine toast contract when notification ordering, persisted thresholds, or the per-profile lock changes.
---

Read the [executable specification and its scope](../../../quint-specs/README.md). From the repository root run `make verify-rate-limit-toast`. Report scenario and TLC results separately from fixture freshness and Go replay. A passing check does not approve a change to the contract.
