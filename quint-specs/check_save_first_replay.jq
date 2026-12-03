# Project ITF onto the exact step fields consumed by TestQuintSaveFirstReplay.
def replay_steps:
  .states | map({
    action: .["mbt::actionTaken"],
    actor: (.["mbt::nondetPicks"].who | if .tag == "None" then null else .value["#bigint"] | tonumber end),
    recorded: .state.recorded,
    toastCount: (.state.toastCount["#bigint"] | tonumber)
  });

map(replay_steps) as $generated
| $fixture[0].traces as $cases
| {
    deduplicates: ["init", "acquire", "save", "showToast", "release", "acquire", "skipRecorded"],
    save_failure_then_recovery: ["init", "acquire", "saveFailed", "acquire", "save", "showToast", "release"],
    both_saves_fail: ["init", "acquire", "saveFailed", "acquire", "saveFailed"],
    crash_after_save: ["init", "acquire", "save", "crash", "acquire", "skipRecorded"]
  } as $required
| if $fixture[0].generator != $generator then error("replay generator metadata does not match the CI command")
  elif ($generated | length) == 0 then error("Quint generated no replay traces")
  elif ($cases | map(.name) | unique | length) != ($cases | length) then error("duplicate replay case names")
  else
    ($required | to_entries[]) as $scenario
    | if any($cases[]; .name == $scenario.key and [.steps[].action] == $scenario.value)
      then empty else error("missing replay scenario: \($scenario.key)") end
  end,
  ($cases[] | . as $case | if any($generated[]; . == $case.steps)
    then "matched: \($case.name)" else error("stale replay case: \($case.name)") end)
