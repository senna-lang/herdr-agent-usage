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
- `make toast-traces` uses the TypeScript evaluator and a fixed seed to check that every required [Go replay case](../internal/ratelimit/testdata/quint_save_first_traces.json) matches an actual trace generated from the current specification. Use this same target and the CI-pinned Quint and Node.js versions to reproduce the corpus locally; the seed alone does not pin the evaluator or its options.
- `make toast-replay` runs the [Go adapter](../internal/ratelimit/quint_mbt_test.go) on those cases. It compares persisted state and notification requests at callback and invocation boundaries, not at every internal filesystem step. CI already runs this test in its Go matrix.

### Generated implementation replay

On macOS or Linux with Node.js 22+, npm, and Go, run `make toast-mbt`. The
[corpus](../quint-mbt-kit.json) pins Quint, the seed, and the trace budget;
the target pins quint-mbt-kit. This runs the same Go driver against fresh
traces rather than the four checked-in cases. Each trace starts with a clean
state directory and uses the real statusLine notification entry point.

The model's [`replayStep`](rate_limit_toast_save_first.qnt) uses the canonical
actions and only generates a crash after the save, at the callback boundary
where the Go driver can stop a real child. Other crash placements remain
covered by the canonical model check, not the generated Go replay. The replay
checks toast requests, not Herdr delivery confirmations.

The Kit saves reproducible failures under `quint-specs/regressions/rate-limit-toast/`
and replays them on later runs, including uncommitted files. Keep a trace that
reproduces a bug in the implementation with its fix; discard traces caused by
an incorrect model or replay driver.
