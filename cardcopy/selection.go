package cardcopy

import (
	"fmt"
	"strings"
	"time"

	"github.com/wdphoto/cardBot/analyze"
)

type SelectionMode string

const (
	SelectAll       SelectionMode = "all"
	SelectPhotos    SelectionMode = "photos"
	SelectVideos    SelectionMode = "videos"
	SelectStarred   SelectionMode = "selects"
	SelectToday     SelectionMode = "today"
	SelectYesterday SelectionMode = "yesterday"
)

// Selection freezes the requested mode and, for a relative-day choice, its
// calendar date at command start. The zero value is not an all-file request.
type Selection struct {
	mode SelectionMode
	date string
}

func ResolveSelection(value string, at time.Time) (Selection, error) {
	var s Selection
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "all", "a":
		s.mode = SelectAll
	case "photos", "p":
		s.mode = SelectPhotos
	case "videos", "v":
		s.mode = SelectVideos
	case "selects", "starred", "s":
		s.mode = SelectStarred
	case "today", "t":
		s.mode, s.date = SelectToday, at.Format("2006-01-02")
	case "yesterday", "y":
		s.mode, s.date = SelectYesterday, at.AddDate(0, 0, -1).Format("2006-01-02")
	default:
		return s, fmt.Errorf("unknown selection %q; choose all, photos, videos, selects, today or yesterday", value)
	}
	return s, nil
}

func (s Selection) Mode() SelectionMode { return s.mode }
func (s Selection) Date() string        { return s.date }

// CompletionKey scopes relative-day session completion to the selected day.
func (s Selection) CompletionKey() string {
	if s.date != "" {
		return string(s.mode) + ":" + s.date
	}
	return string(s.mode)
}

// ApplyTo uses the same DCIM-relative metadata for menu/finite planning. Only
// an explicit all selection may produce a nil predicate. PlanCopy, not the
// filter, resolves associated sidecars and stable whole-card timestamp names.
func (s Selection) ApplyTo(opts *Options, result *analyze.Result) error {
	var filter func(string, string) bool
	switch s.mode {
	case SelectAll:
		// nil means all to the planner.
	case SelectPhotos:
		filter = func(_, ext string) bool { return analyze.IsPhoto(ext) }
	case SelectVideos:
		filter = func(_, ext string) bool { return analyze.IsVideo(ext) }
	case SelectStarred:
		filter = func(rel, _ string) bool { return result != nil && result.FileRatings[rel] > 0 }
	case SelectToday, SelectYesterday:
		filter = func(rel, ext string) bool {
			return analyze.IsPhoto(ext) && result != nil && result.FileDates[rel] == s.date
		}
	default:
		return fmt.Errorf("invalid copy selection")
	}
	opts.Filter = filter
	if result != nil {
		opts.FileDates = result.FileDates
		opts.FileDateTimes = result.FileDateTimes
	} else {
		opts.FileDates, opts.FileDateTimes = nil, nil
	}
	return nil
}
