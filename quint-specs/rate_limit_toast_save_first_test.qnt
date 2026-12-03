module rate_limit_toast_save_first_test {
  import rate_limit_toast_save_first.* from "./rate_limit_toast_save_first"

  run savedToastIsNotRepeatedTest =
    init
      .then(acquire(0))
      .then(save(0))
      .then(showToast(0))
      .then(release(0))
      .then(acquire(1))
      .then(skipRecorded(1))
      .expect(state.toastCount == 1)

  run failedSaveCanBeRetriedTest =
    init
      .then(acquire(0))
      .then(saveFailed(0))
      .expect(state.toastCount == 0 and not(state.recorded))
      .then(acquire(1))
      .then(save(1))
      .then(showToast(1))
      .expect(state.toastCount == 1)

  run crashAfterSaveLosesToastTest =
    init
      .then(acquire(0))
      .then(save(0))
      .then(crash(0))
      .then(acquire(1))
      .then(skipRecorded(1))
      .expect(notificationLost)
}
