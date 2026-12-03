//go:build unix

/**
 * Unix-only ensure-binary tests: they signal processes (syscall.Kill), which
 * has no portable Go equivalent on Windows.
 */

package setup

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestEnsureBinary_KillingInstallerShellKeepsStageOfLiveSubshell covers the
// window the owner must survive: the installer shell is killed while its
// staging subshell is still downloading. A parallel installer must keep that
// stage, since its owner is alive, and the held download must still finish.
func TestEnsureBinary_KillingInstallerShellKeepsStageOfLiveSubshell(t *testing.T) {
	o := ensureReleaseOpts()
	o.holdGh = true
	sb := newEnsureSandbox(t, o)
	payload := ensurePayload("release", 0)
	sb.publish(ensureTestTag, ensureTestAsset, payload)
	sb.publish(ensureTestTag, "SHA256SUMS", ensureSums(payload, "  "))
	release := filepath.Join(sb.hold, "release")
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o644) })

	first := sb.startInstaller("--in-tree")
	waitFor(t, "the staging subshell to reach its download", func() bool {
		return ensurePathExists(filepath.Join(sb.hold, "ready"))
	})
	stage := sb.soleStage()
	owner := stageOwnerPID(t, stage)
	if owner == first.Process.Pid {
		t.Fatalf("stage %s carries installer shell PID %d, not the staging subshell", stage, owner)
	}
	// Kill only the installer shell. Its staging subshell stays blocked in the
	// held download.
	if err := first.Process.Kill(); err != nil {
		t.Fatalf("kill installer shell: %v", err)
	}
	_ = first.Wait()
	if err := syscall.Kill(owner, 0); err != nil {
		t.Fatalf("staging subshell %d is not alive after its installer was killed: %v", owner, err)
	}

	second := sb.run(nil, "--in-tree")
	sb.assertExit(second, 0)
	if !ensurePathExists(filepath.Join(sb.repo, "bin", stage)) {
		t.Fatalf("parallel installer removed the live stage %s", stage)
	}

	ensureWriteFile(t, release, nil, 0o644)
	waitFor(t, "the staging subshell to finish", func() bool {
		return !ensurePathExists(filepath.Join(sb.repo, "bin", stage))
	})
	sb.assertInstalled(string(payload))
	sb.assertBinEntries("usagebar")
}
