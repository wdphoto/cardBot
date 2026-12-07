package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrConfigConflict means the settings are not safe to replace without
// resolving a failed precondition, such as an unknown schema or changed file.
var ErrConfigConflict = errors.New("settings conflict")

// Observation keeps the bytes and identity of the file that supplied these
// values. Presence distinguishes a saved value equal to a default from an
// omitted field. Runtime overrides must not change the observed bytes.
type Observation struct {
	Config   *Config
	Status   LoadStatus
	Warnings []string
	Present  map[string]bool
	path     string
	data     []byte
	info     os.FileInfo
}

func Observe(path string) (Observation, error) {
	o := Observation{Config: Defaults(), path: path}
	data, info, err := readSettingsFile(path)
	if os.IsNotExist(err) {
		o.Status = LoadMissing
		return o, nil
	}
	if err != nil {
		return o, fmt.Errorf("reading config: %w", err)
	}
	o.data, o.info = data, info
	o.Config, o.Warnings, o.Status = decodeSettings(data)
	if o.Status == LoadValid {
		o.Present = fieldPresence(data)
	}
	return o, nil
}

func readSettingsFile(path string) ([]byte, os.FileInfo, error) {
	// Do not open FIFOs or device files as configuration. Reading a regular
	// symlink target is compatible with the legacy read path; saves below
	// refuse to replace the symlink itself.
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: config is not a regular file: %s", ErrConfigConflict, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: config is not a regular file: %s", ErrConfigConflict, path)
	}
	data, err := io.ReadAll(f)
	return data, info, err
}

// JSON null leaves a scalar's current value unchanged. Decode presence using
// the same struct matching/merge rules as Config (including case-insensitive
// keys) rather than comparing the resulting values with defaults.
type seenField bool

func (s *seenField) UnmarshalJSON(data []byte) error {
	if !bytes.Equal(data, []byte("null")) {
		*s = true
	}
	return nil
}

func fieldPresence(data []byte) map[string]bool {
	var seen struct {
		Destination struct {
			Path seenField `json:"path"`
		} `json:"destination"`
		Naming struct {
			Mode seenField `json:"mode"`
		} `json:"naming"`
		Daemon struct {
			Enabled      seenField       `json:"enabled"`
			StartAtLogin seenField       `json:"start_at_login"`
			TerminalApp  seenField       `json:"terminal_app"`
			LaunchArgs   json.RawMessage `json:"launch_args"`
			Debug        seenField       `json:"debug"`
		} `json:"daemon"`
		Output struct {
			Color seenField `json:"color"`
		} `json:"output"`
		Advanced struct {
			BufferSizeKB seenField `json:"buffer_size_kb"`
			ExifWorkers  seenField `json:"exif_workers"`
			LogFile      seenField `json:"log_file"`
			VerifyMode   seenField `json:"verify_mode"`
			CheckUpdates seenField `json:"check_updates"`
		} `json:"advanced"`
	}
	// The typed decode of these same bytes already succeeded.
	if err := json.Unmarshal(data, &seen); err != nil {
		return nil
	}
	return map[string]bool{
		"destination.path":      bool(seen.Destination.Path),
		"naming.mode":           bool(seen.Naming.Mode),
		"daemon.enabled":        bool(seen.Daemon.Enabled),
		"daemon.start_at_login": bool(seen.Daemon.StartAtLogin),
		"daemon.terminal_app":   bool(seen.Daemon.TerminalApp),
		// A null launch-argument list requests the built-in default; an
		// explicit empty array is a supplied file value.
		"daemon.launch_args":      seen.Daemon.LaunchArgs != nil && !bytes.Equal(seen.Daemon.LaunchArgs, []byte("null")),
		"daemon.debug":            bool(seen.Daemon.Debug),
		"output.color":            bool(seen.Output.Color),
		"advanced.buffer_size_kb": bool(seen.Advanced.BufferSizeKB),
		"advanced.exif_workers":   bool(seen.Advanced.ExifWorkers),
		"advanced.log_file":       bool(seen.Advanced.LogFile),
		"advanced.verify_mode":    bool(seen.Advanced.VerifyMode),
		"advanced.check_updates":  bool(seen.Advanced.CheckUpdates),
	}
}

// CheckWritable rejects unsafe replacement before asking for answers, and
// again just before publication. The comparison detects observed edits; it
// is not a cross-process lock or a portable atomic compare-and-swap.
func (o Observation) CheckWritable() error {
	if o.path == "" || (o.Status != LoadMissing && o.Status != LoadValid) {
		return fmt.Errorf("%w: config at %q is not known to be valid or missing; repair it first", ErrConfigConflict, o.path)
	}
	info, err := os.Lstat(o.path)
	if o.Status == LoadMissing && os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: config disappeared since it was read: %s", ErrConfigConflict, o.path)
		}
		return err
	}
	if !info.Mode().IsRegular() || o.Status == LoadMissing || o.info == nil || !os.SameFile(o.info, info) {
		return fmt.Errorf("%w: config file changed or is not a regular file: %s", ErrConfigConflict, o.path)
	}
	data, current, err := readSettingsFile(o.path)
	if err != nil {
		return err
	}
	if !os.SameFile(o.info, current) || !bytes.Equal(o.data, data) {
		return fmt.Errorf("%w: config changed since it was read: %s", ErrConfigConflict, o.path)
	}
	return nil
}

// SetupValues contains only the answers explicitly accepted for persistence.
// An omitted VerifyMode leaves the saved choice (or built-in default) alone.
type SetupValues struct {
	DestinationPath string
	NamingMode      string
	VerifyMode      string
}

// SaveSetup patches only the requested settings, preserving other saved JSON
// including fields unknown to this build. The caller must obtain consent.
func (o Observation) SaveSetup(ctx context.Context, values SetupValues) (*Config, error) {
	if strings.TrimSpace(values.DestinationPath) == "" || strings.ContainsRune(values.DestinationPath, '\x00') {
		return nil, fmt.Errorf("destination path must be non-empty and contain no NUL bytes")
	}
	naming, ok := ParseNamingMode(values.NamingMode)
	if !ok {
		return nil, fmt.Errorf("unsupported naming mode %q", values.NamingMode)
	}
	verify, ok := ParseVerifyMode(values.VerifyMode)
	if values.VerifyMode != "" && !ok {
		return nil, fmt.Errorf("unsupported verification mode %q", values.VerifyMode)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := o.CheckWritable(); err != nil {
		return nil, err
	}
	fields := make(map[string]json.RawMessage)
	if o.Status == LoadValid {
		var err error
		fields, err = uniqueObject(o.data)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfigConflict, err)
		}
	} else {
		fields["$schema"], _ = json.Marshal(schemaVersion)
	}
	next := *o.Config
	next.Destination.Path = ContractPath(values.DestinationPath)
	next.Naming.Mode = naming
	updates := []struct{ section, field, value string }{
		{"destination", "path", next.Destination.Path},
		{"naming", "mode", next.Naming.Mode},
	}
	if values.VerifyMode != "" {
		next.Advanced.VerifyMode = verify
		updates = append(updates, struct{ section, field, value string }{"advanced", "verify_mode", verify})
	}
	for _, update := range updates {
		if err := patchString(fields, update.section, update.field, update.value); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfigConflict, err)
		}
	}
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := writeConfigChecked(o.path, data, func() error {
		if err := o.CheckWritable(); err != nil {
			return err
		}
		return ctx.Err()
	}); err != nil {
		return nil, err
	}
	return &next, nil
}

// Refuse ambiguous duplicate keys in objects we reserialize: merging through
// a raw map could otherwise discard values that the typed JSON decoder merged.
func uniqueObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, fmt.Errorf("expected a settings object")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("invalid settings key")
		}
		if _, exists := fields[matchingKey(fields, key)]; exists {
			return nil, fmt.Errorf("ambiguous duplicate settings key %q; repair it first", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	return fields, nil
}

func matchingKey(fields map[string]json.RawMessage, key string) string {
	for existing := range fields {
		if strings.EqualFold(existing, key) {
			return existing
		}
	}
	return key
}

func patchString(fields map[string]json.RawMessage, section, field, value string) error {
	data, _ := json.Marshal(value)
	return patchValue(fields, section, field, data)
}

func patchValue(fields map[string]json.RawMessage, section, field string, value json.RawMessage) error {
	section = matchingKey(fields, section)
	group := make(map[string]json.RawMessage)
	if raw := fields[section]; raw != nil && !bytes.Equal(raw, []byte("null")) {
		var err error
		group, err = uniqueObject(raw)
		if err != nil {
			return err
		}
	}
	group[matchingKey(group, field)] = value
	data, err := json.Marshal(group)
	if err == nil {
		fields[section] = data
	}
	return err
}
