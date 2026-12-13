// Save-before-display protocol for the README's once-per-window guarantee.
// Compare rate_limit_toast.qnt for the historical display-before-save behavior.
// Two RunRateLimitCheckWithThresholdsIn calls for one profile, window and
// threshold share a flock and a bit committed by atomic rename. A failed save
// leaves the bit unchanged. A process crash releases the lock without rolling
// back a completed rename or display. The external notify --json path (including
// mixed runs), power loss, read/delivery errors, and input changes are excluded.
// Revisit if the lock, save, or delivery ordering changes.
module rate_limit_toast_save_first {
  type RunId = int
  type Phase = Pending | Locked | Reserved | Shown | Finished | Crashed
  type State = { phases: RunId -> Phase, recorded: bool, toastCount: int }

  pure val RUNS = Set(0, 1)
  var state: State

  pure def holdsLock(phase: Phase): bool =
    phase == Locked or phase == Reserved or phase == Shown

  pure def advance(s: State, who: RunId, phase: Phase): State =
    { ...s, phases: s.phases.put(who, phase) }

  pure val initialState: State =
    { phases: RUNS.mapBy(_ => Pending), recorded: false, toastCount: 0 }

  action init: bool = state' = initialState

  action acquire(who: RunId): bool = all {
    state.phases.get(who) == Pending,
    RUNS.forall(id => not(holdsLock(state.phases.get(id)))),
    state' = advance(state, who, Locked),
  }

  // Only the invocation that successfully records the threshold may notify.
  action save(who: RunId): bool = all {
    state.phases.get(who) == Locked,
    not(state.recorded),
    state' = advance({ ...state, recorded: true }, who, Reserved),
  }

  action saveFailed(who: RunId): bool = all {
    state.phases.get(who) == Locked,
    not(state.recorded),
    state' = advance(state, who, Finished),
  }

  action skipRecorded(who: RunId): bool = all {
    state.phases.get(who) == Locked,
    state.recorded,
    state' = advance(state, who, Finished),
  }

  action showToast(who: RunId): bool = all {
    state.phases.get(who) == Reserved,
    state' = advance({ ...state, toastCount: state.toastCount + 1 }, who, Shown),
  }

  action release(who: RunId): bool = all {
    state.phases.get(who) == Shown,
    state' = advance(state, who, Finished),
  }

  action crash(who: RunId): bool = all {
    holdsLock(state.phases.get(who)),
    state' = advance(state, who, Crashed),
  }

  action step: bool = {
    nondet who = RUNS.oneOf()
    any {
      acquire(who),
      save(who),
      saveFailed(who),
      skipRecorded(who),
      showToast(who),
      release(who),
      crash(who),
    }
  }

  // The Kit needs a named call to reconstruct saved traces. TLC's
  // initializer cannot be called by another action, so share only its value.
  action initializeReplay: bool = state' = initialState
  action replayInit: bool = initializeReplay

  // The Go driver can stop a child at callback entry: after saving but
  // before the toast request. TLC still checks all crash placements via step.
  action crashAfterSave(who: RunId): bool = all {
    state.phases.get(who) == Reserved,
    crash(who),
  }

  action replayStep: bool = {
    nondet who = RUNS.oneOf()
    any {
      acquire(who),
      save(who),
      saveFailed(who),
      skipRecorded(who),
      showToast(who),
      release(who),
      crashAfterSave(who),
    }
  }

  val atMostOneToast = state.toastCount <= 1
  val noToastWithoutSave = state.toastCount == 0 or state.recorded
  val notificationLost = state.recorded and state.toastCount == 0 and
    RUNS.forall(who => Set(Finished, Crashed).contains(state.phases.get(who)))
}
