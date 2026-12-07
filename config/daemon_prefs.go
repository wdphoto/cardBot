package config

import (
	"context"
	"encoding/json"
	"fmt"
)

// DaemonPatch changes only explicitly requested booleans, leaving the other
// saved fields (including forward-compatible unknown JSON) untouched.
type DaemonPatch struct {
	Enabled      *bool
	StartAtLogin *bool
	Debug        *bool
}

func (o Observation) SaveDaemon(ctx context.Context, patch DaemonPatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := o.CheckWritable(); err != nil {
		return err
	}
	fields := make(map[string]json.RawMessage)
	if o.Status == LoadValid {
		var err error
		fields, err = uniqueObject(o.data)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrConfigConflict, err)
		}
	} else {
		fields["$schema"], _ = json.Marshal(schemaVersion)
	}
	for _, entry := range []struct {
		key   string
		value *bool
	}{{"enabled", patch.Enabled}, {"start_at_login", patch.StartAtLogin}, {"debug", patch.Debug}} {
		if entry.value == nil {
			continue
		}
		value, _ := json.Marshal(*entry.value)
		if err := patchValue(fields, "daemon", entry.key, value); err != nil {
			return fmt.Errorf("%w: %v", ErrConfigConflict, err)
		}
	}
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return writeConfigChecked(o.path, data, func() error {
		if err := o.CheckWritable(); err != nil {
			return err
		}
		return ctx.Err()
	})
}
