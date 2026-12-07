//go:build darwin || linux

package daemon

import (
	"errors"
	"os"
	"syscall"
)

var errProcessLocked = errors.New("process lock is held")

// Ownership is the flock on this open file, not the existence of its name.
// Leave the name in place after unlocking so competing daemons lock the
// same file rather than two different inodes.
type processLock struct{ f *os.File }

func acquireProcessLock(path string) (*processLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errProcessLocked
		}
		return nil, err
	}
	return &processLock{f: f}, nil
}

// LockHeld observes an existing lock without initializing state. The
// shared probe is brief; like PID/process status this is only a snapshot.
func LockHeld(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("daemon lock is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

func (l *processLock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	err := l.f.Close()
	l.f = nil
	return err
}
