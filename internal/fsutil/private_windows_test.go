//go:build windows

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMkdirPrivateRejectsEmptyPath(t *testing.T) {
	err := MkdirPrivate("")
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("MkdirPrivate: got %T %v", err, err)
	}
	if pathErr.Path != "" {
		t.Fatalf("path = %q", pathErr.Path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("MkdirPrivate: %v", err)
	}
}

// fileAllAccess is FILE_ALL_ACCESS (STANDARD_RIGHTS_REQUIRED | SYNCHRONIZE | 0x1FF),
// the mask SDDL "FA" stores in an access-allowed ACE.
const fileAllAccess windows.ACCESS_MASK = 0x001F01FF

func TestPrivateLockOwnerOnlyDACL(t *testing.T) {
	parent := t.TempDir()
	user := currentUserSID(t)
	seedInheritingParentDACL(t, parent, user)
	parentBefore := readDACLSnapshot(t, parent)

	nested := filepath.Join(parent, "component", "leaf")
	if err := MkdirPrivate(nested); err != nil {
		t.Fatalf("MkdirPrivate: %v", err)
	}
	assertOwnerOnly(t, filepath.Join(parent, "component"), user)
	assertOwnerOnly(t, nested, user)

	published := filepath.Join(parent, "published.bin")
	payload := []byte("synthetic-owner-only")
	if err := WritePrivateFile(published, payload); err != nil {
		t.Fatalf("WritePrivateFile: %v", err)
	}
	assertOwnerOnly(t, published, user)
	got, err := os.ReadFile(published)
	if err != nil {
		t.Fatalf("ReadFile published: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("published bytes = %q", got)
	}

	exclusive := filepath.Join(parent, "exclusive.lock")
	excl, err := OpenPrivateExclusive(exclusive)
	if err != nil {
		t.Fatalf("OpenPrivateExclusive: %v", err)
	}
	_ = excl.Close()
	assertOwnerOnly(t, exclusive, user)

	persistent := filepath.Join(parent, "persistent.flock")
	held, err := OpenPrivateLock(persistent)
	if err != nil {
		t.Fatalf("OpenPrivateLock: %v", err)
	}
	_ = held.Close()
	assertOwnerOnly(t, persistent, user)

	legacy := filepath.Join(parent, "legacy.bin")
	if err := os.WriteFile(legacy, []byte("old"), 0o666); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}
	legacyBefore := readDACLSnapshot(t, legacy)
	if !snapshotHasInheritedBroadRead(legacyBefore) {
		t.Fatalf("legacy file did not inherit a broad read ACE: %+v", legacyBefore.aces)
	}
	rewritten := []byte("synthetic-rewritten")
	if err := WritePrivateFile(legacy, rewritten); err != nil {
		t.Fatalf("rewrite legacy: %v", err)
	}
	assertOwnerOnly(t, legacy, user)
	got, err = os.ReadFile(legacy)
	if err != nil {
		t.Fatalf("ReadFile legacy: %v", err)
	}
	if string(got) != string(rewritten) {
		t.Fatalf("legacy bytes = %q", got)
	}

	legacyLock := filepath.Join(parent, "legacy.flock")
	if err := os.WriteFile(legacyLock, []byte("held"), 0o666); err != nil {
		t.Fatalf("seed legacy lock: %v", err)
	}
	lockBefore := readDACLSnapshot(t, legacyLock)
	beforeInfo, err := os.Stat(legacyLock)
	if err != nil {
		t.Fatalf("stat legacy lock: %v", err)
	}
	reopened, err := OpenPrivateLock(legacyLock)
	if err != nil {
		t.Fatalf("reopen legacy lock: %v", err)
	}
	afterInfo, err := reopened.Stat()
	_ = reopened.Close()
	if err != nil {
		t.Fatalf("stat reopened lock: %v", err)
	}
	if !os.SameFile(beforeInfo, afterInfo) {
		t.Fatal("reopen replaced the legacy lock file")
	}
	lockAfter := readDACLSnapshot(t, legacyLock)
	if !lockBefore.equal(lockAfter) {
		t.Fatalf("reopen changed legacy lock ACL\nbefore=%+v\nafter=%+v", lockBefore, lockAfter)
	}
	got, err = os.ReadFile(legacyLock)
	if err != nil {
		t.Fatalf("ReadFile legacy lock: %v", err)
	}
	if string(got) != "held" {
		t.Fatalf("legacy lock bytes = %q", got)
	}

	parentAfter := readDACLSnapshot(t, parent)
	if !parentBefore.equal(parentAfter) {
		t.Fatalf("parent ACL changed\nbefore=%+v\nafter=%+v", parentBefore, parentAfter)
	}
}

func TestWritePrivateFileLongPath(t *testing.T) {
	dir := t.TempDir()
	for len(filepath.Join(dir, "usage.json")) <= 260 {
		dir = filepath.Join(dir, "segment")
	}
	target := filepath.Join(dir, "usage.json")
	payload := []byte("synthetic-long-path")
	if err := WritePrivateFile(target, payload); err != nil {
		t.Fatalf("WritePrivateFile: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("bytes = %q", got)
	}
	assertOwnerOnly(t, explicitExtendedPath(target), currentUserSID(t))
}

// explicitExtendedPath builds the drive or UNC extended form from an absolute
// path. It does not use privatePathUTF16.
func explicitExtendedPath(path string) string {
	if len(path) >= 2 && os.IsPathSeparator(path[0]) && os.IsPathSeparator(path[1]) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}

func currentUserSID(t *testing.T) *windows.SID {
	t.Helper()
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	return tokenUser.User.Sid
}

func seedInheritingParentDACL(t *testing.T, parent string, user *windows.SID) {
	t.Helper()
	// Inheritable full access for the current user, plus an inheritable
	// generic-read ACE for Everyone. The parent is not protected, so a child
	// created without a descriptor inherits both, including the broad read.
	sddl := "D:(A;OICI;FA;;;" + user.String() + ")(A;OICI;GR;;;WD)"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("seed SDDL: %v", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("seed DACL: %v", err)
	}
	err = windows.SetNamedSecurityInfo(
		parent,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
	if err != nil {
		t.Fatalf("SetNamedSecurityInfo: %v", err)
	}
}

type daclSnapshot struct {
	control windows.SECURITY_DESCRIPTOR_CONTROL
	aces    []aceView
}

type aceView struct {
	aceType uint8
	flags   uint8
	mask    windows.ACCESS_MASK
	sid     string
}

func (s daclSnapshot) equal(other daclSnapshot) bool {
	if s.control != other.control || len(s.aces) != len(other.aces) {
		return false
	}
	for i := range s.aces {
		if s.aces[i] != other.aces[i] {
			return false
		}
	}
	return true
}

func readDACLSnapshot(t *testing.T, path string) daclSnapshot {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo %s: %v", path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatalf("Control %s: %v", path, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL %s: %v", path, err)
	}
	if dacl == nil {
		t.Fatalf("DACL %s is empty", path)
	}
	aces := make([]aceView, 0, dacl.AceCount)
	for i := uint16(0); i < dacl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			t.Fatalf("GetAce %s: %v", path, err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		aces = append(aces, aceView{
			aceType: ace.Header.AceType,
			flags:   ace.Header.AceFlags,
			mask:    ace.Mask,
			sid:     sid.String(),
		})
	}
	return daclSnapshot{control: control, aces: aces}
}

func assertOwnerOnly(t *testing.T, path string, user *windows.SID) {
	t.Helper()
	snap := readDACLSnapshot(t, path)
	if snap.control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s DACL is not protected: control=%#x", path, snap.control)
	}
	if len(snap.aces) != 1 {
		t.Fatalf("%s ACE count = %d, want 1 (%+v)", path, len(snap.aces), snap.aces)
	}
	ace := snap.aces[0]
	if ace.aceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		t.Fatalf("%s ACE type = %d", path, ace.aceType)
	}
	if ace.flags != 0 {
		t.Fatalf("%s ACE flags = %#x, want no inherit", path, ace.flags)
	}
	if ace.mask != fileAllAccess {
		t.Fatalf("%s ACE mask = %#x, want FILE_ALL_ACCESS", path, ace.mask)
	}
	if ace.sid != user.String() {
		t.Fatalf("%s ACE SID = %s, want %s", path, ace.sid, user.String())
	}
	if ace.flags&windows.INHERITED_ACE != 0 {
		t.Fatalf("%s has an inherited ACE", path)
	}
}

func snapshotHasInheritedBroadRead(snap daclSnapshot) bool {
	for _, ace := range snap.aces {
		if ace.aceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		if ace.flags&windows.INHERITED_ACE == 0 {
			continue
		}
		broad := ace.sid == "S-1-1-0" && (ace.mask&windows.GENERIC_READ != 0 || ace.mask&windows.FILE_GENERIC_READ == windows.FILE_GENERIC_READ)
		if broad {
			return true
		}
	}
	return false
}
