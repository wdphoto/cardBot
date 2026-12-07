package daemon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// publishPID runs under the daemon singleton lock. PID is an advisory
// observation, not a lock. Replace atomically; never truncate a symlink or
// clean up a PID file that this invocation did not successfully publish.
func publishPID(path string, pid int) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("PID path is not a regular file: %s", path)
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cardbot-pid-*")
	if err != nil {
		return nil, err
	}
	tmp := f.Name()
	published := false
	defer func() {
		_ = f.Close()
		if !published {
			_ = os.Remove(tmp)
		}
	}()
	data := []byte(strconv.Itoa(pid))
	if err := f.Chmod(0644); err != nil {
		return nil, err
	}
	if _, err := f.Write(data); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	owned, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	// A noncooperating change of the target during staging is not consent.
	current, err := os.Lstat(path)
	if !(os.IsNotExist(err) && info == nil) && (err != nil || info == nil || !os.SameFile(info, current)) {
		return nil, fmt.Errorf("PID path changed before publication: %s", path)
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, err
	}
	published = true
	return func() error {
		current, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !os.SameFile(owned, current) {
			return fmt.Errorf("PID file changed; retained %s", path)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("PID contents changed; retained %s", path)
		}
		return os.Remove(path)
	}, nil
}
