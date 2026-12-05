//go:build windows

// Windows owner-only constructors. Missing directories and new files receive
// a protected DACL at creation. Existing directories are not modified, and a
// failure to build that descriptor never falls back to a nil security
// attribute. Volumes that do not persist ACLs are rejected before creation
// because Windows would otherwise ignore the descriptor.
package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func mkdirAllPrivate(dir string) error {
	if dir == "" {
		return &os.PathError{Op: "mkdir", Path: dir, Err: syscall.ENOENT}
	}
	sa, err := protectedOwnerSecurityAttributes()
	if err != nil {
		return &os.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	return mkdirAllProtected(dir, sa)
}

// mkdirAllProtected creates each missing component and leaves an existing
// directory, including one that won a create race, untouched.
func mkdirAllProtected(path string, sa *windows.SecurityAttributes) error {
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() {
			return nil
		}
		return &os.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
	} else if !os.IsNotExist(err) {
		return err
	}

	// filepath.Dir keeps Windows volume, UNC, and separator semantics. A parent
	// equal to path is a root and is not created.
	parent := filepath.Dir(path)
	if parent != "" && parent != path {
		if err := mkdirAllProtected(parent, sa); err != nil {
			return err
		}
	}
	return createProtectedDirectory(path, sa)
}

func createProtectedDirectory(path string, sa *windows.SecurityAttributes) error {
	if err := requireOwnerSecurityAttributes(sa); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	name, err := privatePathUTF16(path)
	if err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	if err := requirePersistentACLs(path); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: unwrapErrno(err)}
	}
	err = windows.CreateDirectory(name, sa)
	if err == nil {
		return nil
	}
	// A raced create of a directory is success. A file at this path is not,
	// and access denied is not reported as existence.
	if isCreateCollision(err) {
		fi, statErr := os.Stat(path)
		if statErr == nil && fi.IsDir() {
			return nil
		}
		if statErr == nil {
			return &os.PathError{Op: "mkdir", Path: path, Err: syscall.ENOTDIR}
		}
	}
	return &os.PathError{Op: "mkdir", Path: path, Err: unwrapErrno(err)}
}

func createPrivateTemp(dir, pattern string) (*os.File, error) {
	prefix, suffix, err := tempPrefixSuffix(pattern)
	if err != nil {
		return nil, &os.PathError{Op: "createtemp", Path: pattern, Err: err}
	}
	sa, err := protectedOwnerSecurityAttributes()
	if err != nil {
		return nil, &os.PathError{Op: "createtemp", Path: filepath.Join(dir, pattern), Err: err}
	}
	const maxCreates = 10000
	for range maxCreates {
		token, err := randomTempToken()
		if err != nil {
			return nil, &os.PathError{Op: "createtemp", Path: filepath.Join(dir, pattern), Err: err}
		}
		name := filepath.Join(dir, prefix+token+suffix)
		f, err := createNewPrivateFile(name, sa, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT)
		if err == nil {
			return f, nil
		}
		if isCreateCollision(err) {
			continue
		}
		return nil, err
	}
	return nil, &os.PathError{Op: "createtemp", Path: filepath.Join(dir, prefix+"*"+suffix), Err: os.ErrExist}
}

// tempPrefixSuffix mirrors os.CreateTemp: the last asterisk is the random
// slot, and a separator in the pattern is rejected.
func tempPrefixSuffix(pattern string) (prefix, suffix string, err error) {
	for i := 0; i < len(pattern); i++ {
		if os.IsPathSeparator(pattern[i]) {
			return "", "", errors.New("pattern contains path separator")
		}
	}
	if pos := strings.LastIndex(pattern, "*"); pos != -1 {
		prefix, suffix = pattern[:pos], pattern[pos+1:]
	} else {
		prefix = pattern
	}
	return prefix, suffix, nil
}

func randomTempToken() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func createNewPrivateFile(path string, sa *windows.SecurityAttributes, access, share, attrs uint32) (*os.File, error) {
	return openPrivateWindowsFile(path, sa, access, share, windows.CREATE_NEW, attrs)
}

func openPrivateWindowsFile(path string, sa *windows.SecurityAttributes, access, share, disposition, attrs uint32) (*os.File, error) {
	if err := requireOwnerSecurityAttributes(sa); err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	name, err := privatePathUTF16(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := requirePersistentACLs(path); err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: unwrapErrno(err)}
	}
	h, err := windows.CreateFile(name, access, share, sa, disposition, attrs, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: unwrapErrno(err)}
	}
	return os.NewFile(uintptr(h), path), nil
}

// privatePathUTF16 encodes a Win32 path. NT prefixes (\??\) and extended
// prefixes (two separators, '?' or '.', then a separator) are returned as
// given, as are absolute paths shorter than 248 bytes. Other paths are
// normalized with windows.FullPath. A normalized result of 248 bytes or more
// gets \\?\ for a drive path or \\?\UNC\ for a UNC path. Device, already
// extended, and relative results are not prefixed.
func privatePathUTF16(path string) (*uint16, error) {
	if privatePathAsIs(path) {
		return windows.UTF16PtrFromString(path)
	}
	full, err := windows.FullPath(path)
	if err != nil {
		return nil, err
	}
	if len(full) >= 248 {
		full = prefixLongAbsolute(full)
	}
	return windows.UTF16PtrFromString(full)
}

func privatePathAsIs(path string) bool {
	if strings.HasPrefix(path, `\??\`) || hasExtendedDevicePrefix(path) {
		return true
	}
	return filepath.IsAbs(path) && len(path) < 248
}

// hasExtendedDevicePrefix matches \\?\ and \\.\ and the same forms with '/'.
func hasExtendedDevicePrefix(path string) bool {
	if len(path) < 4 || !os.IsPathSeparator(path[0]) || !os.IsPathSeparator(path[1]) {
		return false
	}
	if path[2] != '?' && path[2] != '.' {
		return false
	}
	return os.IsPathSeparator(path[3])
}

func prefixLongAbsolute(path string) string {
	if hasExtendedDevicePrefix(path) || strings.HasPrefix(path, `\??\`) || !filepath.IsAbs(path) {
		return path
	}
	if len(path) >= 2 && os.IsPathSeparator(path[0]) && os.IsPathSeparator(path[1]) {
		return `\\?\UNC\` + path[2:]
	}
	if len(path) >= 2 && path[1] == ':' {
		return `\\?\` + path
	}
	return path
}

// requirePersistentACLs opens the parent of target without OPEN_REPARSE_POINT
// so mount and junction resolution follow the path Windows will use for the
// new object. Creation is refused when that volume lacks persistent ACLs;
// the caller must not fall back to an unprotected create.
func requirePersistentACLs(target string) error {
	parent, err := privatePathUTF16(filepath.Dir(target))
	if err != nil {
		return err
	}
	// FILE_FLAG_BACKUP_SEMANTICS is required to obtain a directory handle.
	// Share all three modes so an in-use parent can still be queried.
	handle, err := windows.CreateFile(
		parent,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)

	var flags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return err
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return windows.ERROR_NOT_SUPPORTED
	}
	return nil
}

func requireOwnerSecurityAttributes(sa *windows.SecurityAttributes) error {
	if sa == nil || sa.SecurityDescriptor == nil {
		return errors.New("owner-only security descriptor required")
	}
	return nil
}

// protectedOwnerSecurityAttributes is an explicit file-all-access ACE for the
// current process user, with SE_DACL_PROTECTED so parent allows are not
// inherited. InheritHandle stays zero.
func protectedOwnerSecurityAttributes() (*windows.SecurityAttributes, error) {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := tokenUser.User.Sid.String()
	if sid == "" {
		return nil, errors.New("current user SID is empty")
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}, nil
}

func isCreateCollision(err error) bool {
	return errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS)
}

func unwrapErrno(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}
