# Quint verification

## Direct statusLine toast verification

Review the [save-first specification](rate_limit_toast_save_first.qnt) as the intended contract, alongside its [scenarios](rate_limit_toast_save_first_test.qnt). The [old model](rate_limit_toast.qnt) and its [counterexample scenarios](rate_limit_toast_test.qnt) explain why displaying before saving was rejected; the old model is not the contract.

**Review decision:** Does the order of `save`, `showToast`, and `crash` represent the intended tradeoff? Inspect `atMostOneToast`, `noToastWithoutSave`, and the reachable `notificationLost` case. The safety claim is about requesting a toast, not whether the user sees it. A checker pass cannot decide whether losing a toast is acceptable.

**Scope:** Two invocations of [`RunRateLimitCheckWithThresholdsIn`](../internal/ratelimit/run.go) share one profile, window, threshold, and lock. The model treats a successful [state-file rename](../internal/ratelimit/statestore.go) as atomic across process crashes. It does not cover power loss, input or window changes, external delivery, or failures in reading state or delivering the notification.

### Rerun locally

From the repository root, with Quint 0.34.0, Java, Node.js 22+, npm, Go and `make`:

```sh
make verify-rate-limit-toast
```

- `make toast-scenarios` typechecks and runs both scenario suites. `make toast-invariants` uses TLC to explore the intended finite instance.
- `make toast-mbt` uses the [pinned corpus](../quint-mbt-kit.json) and the runner version pinned in the [Makefile](../Makefile). Quint rechecks the saved ITF traces against the current model; the Kit also generates and supplies 32 fresh traces. The test reports completion for each trace, and the target fails if any saved trace was not rechecked. CI runs the same target.
- `make toast-replay` runs the four [checked-in ITF cases](../internal/ratelimit/testdata/quint-save-first) with quint-connect-go v0.2.0, without Node or Quint. The normal Go test job also runs these cases: deduplication, recovery after a failed save, two failed saves, and a crash after saving.

Both commands use the same [Go adapter](../internal/ratelimit/quint_mbt_test.go) and real statusLine entry point. The adapter checks the on-disk bucket and the number of notification requests after each trace step. It probes the native lock at acquisition, callback entry, and completion; it does not reproduce concurrent lock contention. The replay's `crashAfterSave` exits a real child at callback entry before issuing a request. Other crash timings remain covered by the canonical TLC model, not by Go replay.

The checked-in scenarios come from traces 0 (deduplication), 12 (recovery), 25 (two failed saves), and 14 (post-save crash) with the [corpus's exact Quint version, seed, and options](../quint-mbt-kit.json). Only the unstable ITF description and timestamp are omitted from those files; the actions, picks, and states are unmodified.

Use `make toast-mbt TOAST_MBT_ARGS='--report /tmp/toast-mbt.json'` for a JSON report, or pass `--seed` in `TOAST_MBT_ARGS` to explore a different corpus. The Kit saves confirmed failures alongside the existing ITF fixtures, with the first failing comparison and trace step in the run log. Inspect the trace before deciding whether to commit it with a fix.

## Automatic update check verification

The [specification](update_check.qnt) and [scenarios](update_check_test.qnt) cover the 24-hour cooldown after a successful automatic check and how simultaneous focus events coalesce. Three automatic invocations share one state directory. An active fetch must exclude contenders even after two minutes, but an abandoned lock must permit recovery after that boundary. A successful fetch starts the cooldown at its invocation time; a failed fetch can be retried immediately. The scope excludes earlier recovery after a crash, manual checks, notifications, network transport, clocks moving backward, and state I/O failures.

Run `make verify-update-check` with the same tools as the toast check. `make update-check-scenarios` and `make update-check-invariants` check the model separately. `make update-check-mbt UPDATE_CHECK_MBT_ARGS='--report /tmp/update-check-mbt.json'` requires Quint to recheck the saved regression and the Go test to replay every supplied trace. It runs [`updatecheck.Run`](../internal/updatecheck/check.go) in subprocesses with a controlled clock and fetch callback, comparing fetch starts, completion or failure, and persisted check time. On a crash step it terminates the actual subprocess. The Quint CI job runs the same target on pull requests and pushes to `main`, and uploads available logs, reports, and traces on failure.

- **Contract:** The maintainer approved `update_check.qnt` at SHA-256 `a566e0d07aaca6e445667d53bd95c94deb6c3f853b5bc90a088431ab8e2b5f8f`, with the four linked scenarios.
- **Model:** All four scenarios passed. TLC checked `noOverlappingFetches` and `noFetchDuringCooldown` across 1,945 distinct reachable states for three invocations and five clock values.
- **Before the fix (`962a7fe`):** The fixed-seed Go replay (`0x16c`) failed 6 of 64 traces at `submit.fetchStarted`. The [shortened trace](../internal/updatecheck/testdata/quint-update-check/0x16c_trace_9.itf.json) starts a fetch at time zero, skips a second call, and submits a third at 121 seconds while the first is still fetching. Go reproduced `expected false, observed true` at step 4.
- **With the fix:** Quint rechecked the unchanged regression against the unchanged model and the Go driver completed all 65 traces (64 fresh and one regression). The saved case and five targeted traces also passed together: a contender at exactly two minutes, recovery from a terminated process with a 121-second-old lock, retry after a failed fetch, cooldown at 23:59:59, and eligibility at 24:00:00. Replay uses no live GitHub requests. The new lock coalesces calls from updated binaries sharing a state directory; concurrent old and new binaries use different lock files and are out of scope.
