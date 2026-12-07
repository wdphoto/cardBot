package cmd

import (
	"fmt"

	"github.com/wdphoto/cardBot/config"
)

// savedSettings is a read-only observation. A caller may use defaults or
// effective overrides without acquiring permission to persist settings.
type savedSettings struct {
	cfg         *config.Config
	path        string
	status      config.LoadStatus
	warnings    []string
	pathErr     error
	loadErr     error
	observation config.Observation
}

func (s savedSettings) readError() error {
	if s.pathErr != nil {
		return fmt.Errorf("resolving config path: %w", s.pathErr)
	}
	return s.loadErr
}

func readSavedSettings() savedSettings {
	s := savedSettings{cfg: config.Defaults()}
	s.path, s.pathErr = config.Path()
	if s.pathErr != nil {
		return s
	}
	o, err := config.Observe(s.path)
	s.observation = o
	s.warnings, s.status, s.loadErr = o.Warnings, o.Status, err
	if o.Config != nil && err == nil {
		s.cfg = o.Config
	}
	return s
}
