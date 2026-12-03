module rate_limit_toast_test {
  import rate_limit_toast.* from "./rate_limit_toast"

  run successfulWriteDeduplicatesTest =
    init
      .then(acquire(0))
      .then(showToast(0))
      .then(finishWrite(0, true))
      .then(release(0))
      .then(acquire(1))
      .then(skipRecorded(1))
      .then(release(1))
      .expect(deduplicated and atMostOneToast)

  run crashBeforeWriteDuplicatesTest =
    init
      .then(acquire(0))
      .then(showToast(0))
      .then(crashBeforeWrite(0))
      .then(acquire(1))
      .then(showToast(1))
      .expect(crashedBeforeWrite and not(atMostOneToast))

  run failedWriteDuplicatesTest =
    init
      .then(acquire(0))
      .then(showToast(0))
      .then(finishWrite(0, false))
      .expect(writeFailed)
      .then(release(0))
      .then(acquire(1))
      .then(showToast(1))
      .expect(not(atMostOneToast))
}
