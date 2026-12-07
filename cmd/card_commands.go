package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
)

type cardSummary struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Brand      string `json:"brand"`
	TotalBytes int64  `json:"total_bytes"`
	UsedBytes  int64  `json:"used_bytes"`
}

func summarizeCard(card *detect.Card) cardSummary {
	return cardSummary{Path: card.Path, Name: card.Name, Brand: card.Brand, TotalBytes: card.TotalBytes, UsedBytes: card.UsedBytes}
}

func newCardCommand(list func(context.Context) ([]*detect.Card, error), version string) *cobra.Command {
	if list == nil {
		list = detect.ListCards
	}
	group := newCommandGroup("card", "Discover, inspect, preview and copy camera cards")
	group.AddCommand(newCardListCommand(list), newCardInspectCommand(), newCardCopyCommand(version))
	return group
}

func newCardListCommand(list func(context.Context) ([]*detect.Card, error)) *cobra.Command {
	c := &cobra.Command{
		Use:   "list",
		Short: "List detected memory cards once",
		Args:  noArgs("card list"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			cards, err := list(cmd.Context())
			if err != nil {
				return fmt.Errorf("listing cards: %w", err)
			}
			result := make([]cardSummary, 0, len(cards))
			for _, card := range cards {
				result = append(result, summarizeCard(card))
			}
			return renderResult(cmd, result, func(w io.Writer) error {
				if len(result) == 0 {
					_, err := fmt.Fprintln(w, "No cards detected.")
					return err
				}
				var text strings.Builder
				for _, card := range result {
					fmt.Fprintf(&text, "%q  %s  %s / %s\n", card.Path, card.Brand, fsutil.FormatBytes(card.UsedBytes), fsutil.FormatBytes(card.TotalBytes))
				}
				_, err := io.WriteString(w, text.String())
				return err
			})
		},
	}
	addJSONFlag(c)
	return c
}

func cardTargetArgs(cmd *cobra.Command, args []string) error {
	if len(args) != 1 || !validPath(args[0]) {
		return invocationError(cmd, fmt.Errorf("provide exactly one non-empty card path (no NUL bytes)"))
	}
	return nil
}

// Only initial acquisition of the explicit target is a not-found error.
// A missing internal DCIM entry during analysis is not a missing target.
func scanExplicitCard(ctx context.Context, path string, workers int) (*detect.Card, *analyze.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	expanded, err := config.ExpandPath(path)
	if err != nil {
		return nil, nil, fmt.Errorf("expanding card path: %w", err)
	}
	source, err := fsutil.IdentifySource(expanded)
	if err != nil {
		err = fmt.Errorf("acquiring requested card %q: %w", path, err)
		if errors.Is(err, os.ErrNotExist) {
			err = targetNotFound(err)
		}
		return nil, nil, err
	}
	card, err := detect.ObserveSource(ctx, source)
	if err != nil {
		return nil, nil, err
	}
	a := analyze.NewForSource(source)
	a.SetWorkers(workers)
	result, err := a.Analyze(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("analyzing card %q: %w", card.Path, err)
	}
	return card, result, nil
}

type mediaDate struct {
	Date       string   `json:"date"`
	FileCount  int      `json:"file_count"`
	Bytes      int64    `json:"bytes"`
	Extensions []string `json:"extensions"`
}

type mediaSummary struct {
	FileCount    int         `json:"file_count"`
	TotalBytes   int64       `json:"total_bytes"`
	PhotoCount   int         `json:"photo_count"`
	PhotoBytes   int64       `json:"photo_bytes"`
	VideoCount   int         `json:"video_count"`
	VideoBytes   int64       `json:"video_bytes"`
	StarredCount int         `json:"starred_count"`
	Dates        []mediaDate `json:"dates"`
	Bodies       []string    `json:"bodies"`
	Lenses       []string    `json:"lenses"`
}

type receiptSummary struct {
	State             string              `json:"state"`
	HasRecordedIngest bool                `json:"has_recorded_ingest"`
	Entries           []dotfile.CopyEntry `json:"entries"`
}

type inspectReport struct {
	Card     cardSummary    `json:"card"`
	Media    mediaSummary   `json:"media"`
	Receipt  receiptSummary `json:"receipt"`
	Warnings []string       `json:"warnings"`
}

func summarizeInspection(card *detect.Card, result *analyze.Result, history dotfile.HistoryObservation) inspectReport {
	r := inspectReport{
		Card: summarizeCard(card),
		Media: mediaSummary{
			FileCount: result.FileCount, TotalBytes: result.TotalSize,
			PhotoCount: result.PhotoCount, PhotoBytes: result.PhotoSize,
			VideoCount: result.VideoCount, VideoBytes: result.VideoSize, StarredCount: result.Starred,
			Dates: []mediaDate{}, Bodies: append([]string{}, result.Bodies...), Lenses: append([]string{}, result.Lenses...),
		},
		Receipt:  receiptSummary{State: history.State, Entries: []dotfile.CopyEntry{}},
		Warnings: append([]string{}, result.Warnings...),
	}
	for _, group := range result.Groups {
		r.Media.Dates = append(r.Media.Dates, mediaDate{Date: group.Date, FileCount: group.FileCount, Bytes: group.Size, Extensions: append([]string{}, group.Extensions...)})
	}
	for _, entry := range history.Status.Entries {
		if !entry.Timestamp.IsZero() {
			r.Receipt.Entries = append(r.Receipt.Entries, entry)
		}
	}
	r.Receipt.HasRecordedIngest = len(r.Receipt.Entries) > 0
	if history.Warning != "" {
		r.Warnings = append(r.Warnings, history.Warning)
	}
	return r
}

func newCardInspectCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "inspect PATH",
		Short: "Analyze one card without launching a session",
		Args:  cardTargetArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			card, result, err := scanExplicitCard(ctx, args[0], config.Defaults().Advanced.ExifWorkers)
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			history := dotfile.ObserveSource(card.Source)
			if err := card.Source.Check(); err != nil {
				return err
			}
			r := summarizeInspection(card, result, history)
			return renderResult(cmd, r, func(w io.Writer) error { return writeInspection(w, r) })
		},
	}
	addJSONFlag(c)
	return c
}

func writeInspection(w io.Writer, r inspectReport) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Card: %q (%s)\nStorage: %s / %s\n", r.Card.Path, r.Card.Brand, fsutil.FormatBytes(r.Card.UsedBytes), fsutil.FormatBytes(r.Card.TotalBytes))
	fmt.Fprintf(&text, "Media: %d photos, %d videos, %d starred — %s\n", r.Media.PhotoCount, r.Media.VideoCount, r.Media.StarredCount, fsutil.FormatBytes(r.Media.TotalBytes))
	if len(r.Media.Bodies) > 0 {
		fmt.Fprintf(&text, "Cameras: %q\n", r.Media.Bodies)
	}
	if len(r.Media.Lenses) > 0 {
		fmt.Fprintf(&text, "Lenses: %q\n", r.Media.Lenses)
	}
	for _, date := range r.Media.Dates {
		fmt.Fprintf(&text, "  %s: %d media files, %s (%s)\n", date.Date, date.FileCount, fsutil.FormatBytes(date.Bytes), strings.Join(date.Extensions, ", "))
	}
	if r.Receipt.HasRecordedIngest || r.Receipt.State == "absent" || r.Receipt.State == "readable" {
		fmt.Fprintf(&text, "%s\n", dotfile.FormatStatus(dotfile.Status{Copied: r.Receipt.HasRecordedIngest, Entries: r.Receipt.Entries}))
	} else {
		fmt.Fprintf(&text, "Ingest receipt: %s\n", r.Receipt.State)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(&text, "Warning: %s\n", warning)
	}
	_, err := io.WriteString(w, text.String())
	return err
}
