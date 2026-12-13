# Direct statusLine toast verification

Review the [save-first specification](rate_limit_toast_save_first.qnt) as the intended contract, alongside its [scenarios](rate_limit_toast_save_first_test.qnt). The [old model](rate_limit_toast.qnt) and its [counterexample scenarios](rate_limit_toast_test.qnt) explain why displaying before saving was rejected; the old model is not the contract.

**Review decision:** Does the order of `save`, `showToast`, and `crash` represent the intended tradeoff? Inspect `atMostOneToast`, `noToastWithoutSave`, and the reachable `notificationLost` case. The safety claim is about requesting a toast, not whether the user sees it. A checker pass cannot decide whether losing a toast is acceptable.

**Scope:** Two invocations of [`RunRateLimitCheckWithThresholdsIn`](../internal/ratelimit/run.go) share one profile, window, threshold, and lock. The model treats a successful [state-file rename](../internal/ratelimit/statestore.go) as atomic across process crashes. It does not cover power loss, input or window changes, external delivery, or failures in reading state or delivering the notification.

## Rerun locally

From the repository root, with Quint 0.34.0, Java, Node.js 22+, npm, Go and `make`:

```sh
make verify-rate-limit-toast
```

- `make toast-scenarios` typechecks and runs both scenario suites. `make toast-invariants` uses TLC to explore the intended finite instance.
- `make toast-mbt` uses the [pinned corpus](../quint-mbt-kit.json) and quint-mbt-kit 0.2.0. Quint rechecks the saved ITF traces against the current model; the Kit also generates and supplies 32 fresh traces. The test reports completion for each trace, and the target fails if any saved trace was not rechecked. CI runs the same target.
- `make toast-replay` runs the four [checked-in ITF cases](../internal/ratelimit/testdata/quint-save-first) with quint-connect-go v0.2.0, without Node or Quint. The normal Go test job also runs these cases: deduplication, recovery after a failed save, two failed saves, and a crash after saving.

Both commands use the same [Go adapter](../internal/ratelimit/quint_mbt_test.go) and real statusLine entry point. The adapter checks the on-disk bucket and the number of notification requests after each trace step. It probes the native lock at acquisition, callback entry, and completion; it does not reproduce concurrent lock contention. The replay's `crashAfterSave` exits a real child at callback entry before issuing a request. Other crash timings remain covered by the canonical TLC model, not by Go replay.

The checked-in scenarios come from traces 0 (deduplication), 12 (recovery), 25 (two failed saves), and 14 (post-save crash) with the [corpus's exact Quint version, seed, and options](../quint-mbt-kit.json). Only the unstable ITF description and timestamp are omitted from those files; the actions, picks, and states are unmodified.

Use `make toast-mbt TOAST_MBT_ARGS='--report /tmp/toast-mbt.json'` for a JSON report, or pass `--seed` in `TOAST_MBT_ARGS` to explore a different corpus. The Kit saves confirmed failures alongside the existing ITF fixtures, with the first failing comparison and trace step in the run log. Inspect the trace before deciding whether to commit it with a fix.
