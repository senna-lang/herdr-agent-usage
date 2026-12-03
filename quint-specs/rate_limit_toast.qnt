// Historical display-before-save model, retained to reproduce the duplicate.
// README.md, Rate-limit alerts: each threshold fires once per window.
// Two statusLine invocations see the same crossed threshold in one profile and
// window. They coordinate through one flock and one persisted notification bit.
// Toast delivery succeeds; write failure leaves the old state readable. Power
// loss, read errors, lock timeouts, and window changes are outside this model.
module rate_limit_toast {
  type RunId = int
  type Phase = Pending | Locked | Shown | SaveAttempted | Finished | Crashed
  type State = {
    phases: RunId -> Phase,
    recorded: bool,
    toastCount: int,
  }

  pure val RUNS = Set(0, 1)
  var state: State

  pure def holdsLock(phase: Phase): bool =
    phase == Locked or phase == Shown or phase == SaveAttempted

  pure def advance(s: State, who: RunId, phase: Phase): State =
    { ...s, phases: s.phases.put(who, phase) }

  action init: bool =
    state' = { phases: RUNS.mapBy(_ => Pending), recorded: false, toastCount: 0 }

  // internal/ratelimit/statestore.go: acquireLock and WithLockedStateIn.
  action acquire(who: RunId): bool = all {
    state.phases.get(who) == Pending,
    RUNS.forall(runId => not(holdsLock(state.phases.get(runId)))),
    state' = advance(state, who, Locked),
  }

  // The old statusLine path called notify before writing the updated state.
  action showToast(who: RunId): bool = all {
    state.phases.get(who) == Locked,
    not(state.recorded),
    state' = advance({ ...state, toastCount: state.toastCount + 1 }, who, Shown),
  }

  // If already recorded, any rewrite preserves the bit, so fold it into this step.
  action skipRecorded(who: RunId): bool = all {
    state.phases.get(who) == Locked,
    state.recorded,
    state' = advance(state, who, SaveAttempted),
  }

  // writeClaudeStateIn ignores write errors; the successful rename publishes the bit.
  action finishWrite(who: RunId, succeeded: bool): bool = all {
    state.phases.get(who) == Shown,
    state' = advance({ ...state, recorded: state.recorded or succeeded }, who, SaveAttempted),
  }

  action release(who: RunId): bool = all {
    state.phases.get(who) == SaveAttempted,
    state' = advance(state, who, Finished),
  }

  // Process death in the gap releases the flock, but does not undo the toast.
  action crashBeforeWrite(who: RunId): bool = all {
    state.phases.get(who) == Shown,
    state' = advance(state, who, Crashed),
  }

  action step: bool = {
    nondet who = RUNS.oneOf()
    any {
      acquire(who),
      showToast(who),
      skipRecorded(who),
      finishWrite(who, true),
      finishWrite(who, false),
      release(who),
      crashBeforeWrite(who),
    }
  }

  val waitingForWrite = RUNS.exists(who => state.phases.get(who) == Shown)
  val writeFailed = not(state.recorded) and RUNS.exists(who => state.phases.get(who) == SaveAttempted)
  val crashedBeforeWrite = RUNS.exists(who => state.phases.get(who) == Crashed)
  val deduplicated = state.recorded and state.toastCount == 1 and
    RUNS.forall(who => state.phases.get(who) == Finished)

  // Expected to fail for the old ordering. The save-first model checks this contract.
  val atMostOneToast = state.toastCount <= 1
}
