//go:build !darwin && !linux

package daemon

import (
	"errors"
	"os"
)

var errProcessLocked = errors.New("process lock is held")

// Unlike the Darwin/Linux flock, this fallback claims the filename itself.
// Close must remove it; an unclean exit can leave the name behind.
type processLock struct {
	f    *os.File
	path string
}

func acquireProcessLock(path string) (*processLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, errProcessLocked
		}
		return nil, err
	}
	return &processLock{f: f, path: path}, nil
}

func LockHeld(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return false, errors.New("cannot distinguish active from stale lock on this platform")
}

func (l *processLock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	_ = os.Remove(l.path)
	l.f = nil
	return err
}
