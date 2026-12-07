package launch

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
)

func checkedPlist(binary string) ([]byte, error) {
	data := []byte(renderPlist(binary))
	var p struct {
		Dict struct {
			Label string   `xml:"string"`
			Args  []string `xml:"array>string"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("validating plist: %w", err)
	}
	if p.Dict.Label != label || len(p.Dict.Args) != 2 || p.Dict.Args[0] != binary || p.Dict.Args[1] != "--daemon" {
		return nil, fmt.Errorf("binary path cannot be represented exactly in LaunchAgent plist")
	}
	return data, nil
}

type plistSnapshot struct {
	info os.FileInfo
	data []byte
}

func readPlist(path string) (plistSnapshot, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return plistSnapshot{}, nil
	}
	if err != nil {
		return plistSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return plistSnapshot{}, fmt.Errorf("refusing non-regular plist: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return plistSnapshot{}, err
	}
	return plistSnapshot{info, data}, nil
}

func (old plistSnapshot) check(path string) error {
	now, err := readPlist(path)
	if err != nil {
		return err
	}
	if old.info == nil && now.info == nil {
		return nil
	}
	if old.info == nil || now.info == nil || !os.SameFile(old.info, now.info) || !bytes.Equal(old.data, now.data) {
		return fmt.Errorf("plist changed since preflight: %s", path)
	}
	return nil
}

// A complete same-directory file exists before the job is unloaded.
func stagePlist(dir, pattern string, data []byte, mode os.FileMode) (_ string, retErr error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	success := false
	defer func() {
		_ = f.Close()
		if !success {
			if err := removeOwnedPlist(path); err != nil {
				retErr = fmt.Errorf("%w; %v", retErr, err)
			}
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	success = true
	return path, nil
}

func removeOwnedPlist(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("could not remove temporary/recovery file %s: %w", filepath.Clean(path), err)
	}
	return nil
}
