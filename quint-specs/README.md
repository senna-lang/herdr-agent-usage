# Direct statusLine toast verification

Review the [save-first specification](rate_limit_toast_save_first.qnt) as the intended contract, alongside its [scenarios](rate_limit_toast_save_first_test.qnt). The [old model](rate_limit_toast.qnt) and its [counterexample scenarios](rate_limit_toast_test.qnt) explain why displaying before saving was rejected; the old model is not the contract.

**Review decision:** Does the order of `save`, `showToast`, and `crash` represent the intended tradeoff? Inspect `atMostOneToast`, `noToastWithoutSave`, and the reachable `notificationLost` case. The safety claim is about requesting a toast, not whether the user sees it. A checker pass cannot decide whether losing a toast is acceptable.

**Scope:** Two invocations of [`RunRateLimitCheckWithThresholdsIn`](../internal/ratelimit/run.go) share one profile, window, threshold, and lock. The model treats a successful [state-file rename](../internal/ratelimit/statestore.go) as atomic across process crashes. It does not cover power loss, input or window changes, external delivery, or failures in reading state or delivering the notification.

## Rerun locally

From the repository root, with Quint 0.34.0, Java, `jq`, Go and `make` on PATH (runtime versions in [CI](../.github/workflows/ci.yml)):

```sh
make verify-rate-limit-toast
```

- `make toast-scenarios` typechecks and runs both scenario suites. `make toast-invariants` uses TLC to explore the intended finite instance.
- `make toast-traces` checks that every required [Go replay case](../internal/ratelimit/testdata/quint_save_first_traces.json) matches an actual trace generated from the current specification.
- `make toast-replay` runs the [Go adapter](../internal/ratelimit/quint_mbt_test.go) on those cases. It compares persisted state and notification requests at callback and invocation boundaries, not at every internal filesystem step. CI already runs this test in its Go matrix.
