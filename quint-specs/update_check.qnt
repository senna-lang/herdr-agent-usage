// Automatic update checks share one state directory. A live check excludes
// contenders even when it outlasts the stale-file threshold. A successful
// check starts the cooldown at its invocation time; failed fetches do not.
// After a crash we only exercise recovery once the abandoned file is stale.
module update_check {
  type CallId = int
  type Phase = Idle | Fetching | Finished | Crashed
  type Outcome = Pending | Skipped | Success | Failed
  type Call = { phase: Phase, submittedAt: int, outcome: Outcome }
  type State = { time: int, lastSuccessfulStart: int, calls: CallId -> Call }

  pure val CALLS = Set(0, 1, 2)
  pure val STALE_AFTER = 120
  pure val COOLDOWN = 86400
  pure val TIMES = Set(0, STALE_AFTER, STALE_AFTER + 1, COOLDOWN - 1, COOLDOWN)
  pure val NEVER = -1
  var state: State

  pure val initialState: State = {
    time: 0,
    lastSuccessfulStart: NEVER,
    calls: CALLS.mapBy(_ => { phase: Idle, submittedAt: NEVER, outcome: Pending }),
  }

  action init: bool = state' = initialState
  action initializeReplay: bool = state' = initialState
  action replayInit: bool = initializeReplay

  pure def active(s: State): Set[CallId] =
    CALLS.filter(id => s.calls.get(id).phase == Fetching)

  pure def inCooldown(s: State): bool =
    s.lastSuccessfulStart != NEVER and s.time - s.lastSuccessfulStart < COOLDOWN

  pure def canSubmit(s: State, id: CallId): bool = all {
    s.calls.get(id).phase == Idle,
    CALLS.forall(before => before >= id or s.calls.get(before).phase != Idle),
    // The contract does not prescribe how soon a dead holder must be reclaimed.
    CALLS.forall(old => {
      val call = s.calls.get(old)
      call.phase != Crashed or s.time - call.submittedAt > STALE_AFTER
    }),
  }

  pure def withCall(s: State, id: CallId, call: Call): State =
    { ...s, calls: s.calls.put(id, call) }

  pure def submitCall(s: State, id: CallId): State =
    if (active(s).size() > 0 or inCooldown(s))
      withCall(s, id, { phase: Finished, submittedAt: s.time, outcome: Skipped })
    else
      withCall(s, id, { phase: Fetching, submittedAt: s.time, outcome: Pending })

  pure def finishCall(s: State, id: CallId, outcome: Outcome): State = {
    val call = s.calls.get(id)
    val recorded = if (outcome == Success) call.submittedAt else s.lastSuccessfulStart
    withCall({ ...s, lastSuccessfulStart: recorded }, id, { ...call, phase: Finished, outcome: outcome })
  }

  action submit(id: CallId): bool = all {
    canSubmit(state, id),
    state' = submitCall(state, id),
  }

  action succeed(id: CallId): bool = all {
    state.calls.get(id).phase == Fetching,
    state' = finishCall(state, id, Success),
  }

  action failFetch(id: CallId): bool = all {
    state.calls.get(id).phase == Fetching,
    state' = finishCall(state, id, Failed),
  }

  action crash(id: CallId): bool = all {
    state.calls.get(id).phase == Fetching,
    state' = withCall(state, id, { ...state.calls.get(id), phase: Crashed }),
  }

  action advanceTime(t: int): bool = all {
    TIMES.contains(t) and t > state.time,
    state' = { ...state, time: t },
  }

  action step: bool = {
    nondet id = CALLS.oneOf()
    nondet t = TIMES.oneOf()
    any {
      submit(id),
      succeed(id),
      failFetch(id),
      crash(id),
      advanceTime(t),
    }
  }

  val noOverlappingFetches: bool = active(state).size() <= 1

  val noFetchDuringCooldown: bool = CALLS.forall(first => CALLS.forall(later => {
    val prior = state.calls.get(first)
    val after = state.calls.get(later)
    (first < later and prior.outcome == Success and after.phase != Idle and after.outcome != Skipped)
      implies (after.submittedAt - prior.submittedAt >= COOLDOWN)
  }))
}
