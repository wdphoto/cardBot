package cmd

import "github.com/wdphoto/cardBot/config"

// savedSettings is a read-only observation. A caller may use defaults or
// effective overrides without acquiring permission to persist settings.
type savedSettings struct {
	cfg      *config.Config
	path     string
	status   config.LoadStatus
	warnings []string
	pathErr  error
	loadErr  error
}

func readSavedSettings() savedSettings {
	s := savedSettings{cfg: config.Defaults()}
	s.path, s.pathErr = config.Path()
	if s.pathErr != nil {
		return s
	}
	cfg, warnings, status, err := config.LoadWithStatus(s.path)
	s.warnings, s.status, s.loadErr = warnings, status, err
	if cfg != nil && err == nil {
		s.cfg = cfg
	}
	return s
}
