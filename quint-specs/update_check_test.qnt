module update_check_test {
  import update_check.* from "./update_check"

  run liveFetcherStillExcludesAtStaleAgeTest =
    init
      .then(submit(0))
      .then(advanceTime(STALE_AFTER))
      .then(submit(1))
      .expect(state.calls.get(0).phase == Fetching and state.calls.get(1).outcome == Skipped)
      .then(advanceTime(STALE_AFTER + 1))
      .then(submit(2))
      .expect(state.calls.get(0).phase == Fetching and state.calls.get(2).outcome == Skipped)
      .then(succeed(0))
      .expect(state.lastSuccessfulStart == 0)

  run failureAllowsImmediateRetryTest =
    init
      .then(submit(0))
      .then(failFetch(0))
      .expect(state.lastSuccessfulStart == NEVER)
      .then(submit(1))
      .expect(state.calls.get(1).phase == Fetching)
      .then(succeed(1))
      .expect(state.lastSuccessfulStart == 0)

  run staleCrashAllowsRecoveryTest =
    init
      .then(submit(0))
      .then(crash(0))
      .then(advanceTime(STALE_AFTER + 1))
      .then(submit(1))
      .expect(state.calls.get(1).phase == Fetching)
      .then(succeed(1))
      .expect(state.lastSuccessfulStart == STALE_AFTER + 1)

  run fetchReopensAtCooldownBoundaryTest =
    init
      .then(submit(0))
      .then(succeed(0))
      .then(advanceTime(COOLDOWN - 1))
      .then(submit(1))
      .expect(state.calls.get(1).outcome == Skipped)
      .then(advanceTime(COOLDOWN))
      .then(submit(2))
      .expect(state.calls.get(2).phase == Fetching)
}
