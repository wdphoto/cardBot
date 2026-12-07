package cmd

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/config"
)

const previewDetailLimit = 200

type previewFile struct {
	SourcePath         string                 `json:"source_path"`
	SourceRelativePath string                 `json:"source_relative_path"`
	DestinationPath    string                 `json:"destination_path"`
	Date               string                 `json:"date"`
	SizeBytes          int64                  `json:"size_bytes"`
	Action             cardcopy.PlannedAction `json:"action"`
}

type previewTotals struct {
	Files         int   `json:"files"`
	FilesToCopy   int   `json:"files_to_copy"`
	FilesToSkip   int   `json:"files_to_skip"`
	TotalBytes    int64 `json:"total_bytes"`
	BytesRequired int64 `json:"bytes_required"`
	BytesSkipped  int64 `json:"bytes_skipped"`
}

type previewReport struct {
	CardPath        string        `json:"card_path"`
	DestinationBase string        `json:"destination_base"`
	Selection       string        `json:"selection"`
	SelectionDate   string        `json:"selection_date"`
	NamingMode      string        `json:"naming_mode"`
	VerifyMode      string        `json:"verify_mode"`
	Files           []previewFile `json:"files"`
	Totals          previewTotals `json:"totals"`
	Warnings        []string      `json:"warnings"`
}

func newCardCopyCommand() *cobra.Command {
	var mode string
	var preview bool
	var selection cardcopy.Selection
	c := &cobra.Command{
		Use:   "copy PATH --preview",
		Short: "Preview the exact copy plan without transferring files",
		Long:  "Preview only. Resolve a read-only plan from the acquired card and effective settings. One-shot execution is not available yet.",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cardTargetArgs(cmd, args); err != nil {
				return err
			}
			if !preview {
				return invocationError(cmd, fmt.Errorf("one-shot copying is not available; use --preview to inspect a plan or the interactive session to copy"))
			}
			if err := validateIngestFlags(cmd); err != nil {
				return err
			}
			// Snapshot relative calendar choices before configuration and analysis.
			var err error
			selection, err = cardcopy.ResolveSelection(mode, time.Now())
			if err != nil {
				return invocationError(cmd, err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCopyPreview(cmd, args[0], selection)
		},
	}
	c.Flags().BoolVarP(&preview, "preview", "n", false, "show the plan; do not copy or write history")
	c.Flags().StringVar(&mode, "select", "all", "selection: all, photos, videos, selects, today or yesterday")
	addIngestFlags(c.Flags())
	addJSONFlag(c)
	return c
}

func runCopyPreview(cmd *cobra.Command, path string, selection cardcopy.Selection) error {
	ctx := cmd.Context()
	settings, err := effectiveSettings(cmd, true)
	if err != nil {
		return err
	}
	cfg := settings.Settings
	if !validPath(cfg.Destination.Path) {
		return commandError{code: 5, err: fmt.Errorf("no valid destination configured"), hint: "Provide --dest or run cardbot config setup."}
	}
	dest, err := config.ExpandPath(cfg.Destination.Path)
	if err != nil {
		return fmt.Errorf("expanding destination path: %w", err)
	}
	card, analysis, err := scanExplicitCard(ctx, path, cfg.Advanced.ExifWorkers)
	if err != nil {
		return err
	}
	opts := cardcopy.Options{
		Source: card.Source, CardPath: card.Path, DestBase: dest,
		BufferKB: cfg.Advanced.BufferSizeKB, NamingMode: cfg.Naming.Mode,
		VerifyMode: cfg.Advanced.VerifyMode, DryRun: true,
	}
	if err := selection.ApplyTo(&opts, analysis); err != nil {
		return invocationError(cmd, err)
	}
	// PlanCopy is read-only. Do not enter Execute or the interactive copy
	// lifecycle (including the on-card receipt path) from this command.
	plan, err := cardcopy.PlanCopy(ctx, opts)
	if err != nil {
		return fmt.Errorf("planning ingest: %w", err)
	}
	r := summarizePreview(plan, selection)
	r.Warnings = append(r.Warnings, settings.Warnings...)
	r.Warnings = append(r.Warnings, analysis.Warnings...)
	return renderResult(cmd, r, func(w io.Writer) error { return writePreview(w, r) })
}

func summarizePreview(plan *cardcopy.Plan, selection cardcopy.Selection) previewReport {
	r := previewReport{
		CardPath: plan.Options.CardPath, DestinationBase: plan.Options.DestBase,
		Selection: string(selection.Mode()), SelectionDate: selection.Date(),
		NamingMode: plan.Options.NamingMode, VerifyMode: plan.VerifyMethod,
		Files: make([]previewFile, 0, len(plan.Files)), Warnings: append([]string{}, plan.Warnings...),
		Totals: previewTotals{Files: len(plan.Files), TotalBytes: plan.TotalBytes, BytesRequired: plan.BytesRequired, BytesSkipped: plan.TotalBytes - plan.BytesRequired},
	}
	for _, f := range plan.Files {
		r.Files = append(r.Files, previewFile{SourcePath: f.SourcePath, SourceRelativePath: f.SourceRelPath, DestinationPath: f.DestPath, Date: f.Date, SizeBytes: f.Size, Action: f.Action})
		if f.Action == cardcopy.ActionCopy {
			r.Totals.FilesToCopy++
		} else {
			r.Totals.FilesToSkip++
		}
	}
	return r
}

func writePreview(w io.Writer, r previewReport) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Preview only — nothing copied\nCard: %q\nDestination: %q\nSelection: %s", r.CardPath, r.DestinationBase, r.Selection)
	if r.SelectionDate != "" {
		fmt.Fprintf(&text, " (%s)", r.SelectionDate)
	}
	fmt.Fprintf(&text, "\nNaming: %s\nVerification: %s\n", r.NamingMode, r.VerifyMode)
	for _, f := range r.Files[:min(len(r.Files), previewDetailLimit)] {
		fmt.Fprintf(&text, "  %s  %q -> %q (%d bytes)\n", f.Action, f.SourcePath, f.DestinationPath, f.SizeBytes)
	}
	if hidden := len(r.Files) - previewDetailLimit; hidden > 0 {
		fmt.Fprintf(&text, "  ... %d more files (preview capped at %d; use --json for the full plan)\n", hidden, previewDetailLimit)
	}
	if len(r.Files) == 0 {
		fmt.Fprintln(&text, "No files match the selection.")
	}
	fmt.Fprintf(&text, "%d files planned, %d to copy (%d bytes required), %d to skip (%d bytes)\n", r.Totals.Files, r.Totals.FilesToCopy, r.Totals.BytesRequired, r.Totals.FilesToSkip, r.Totals.BytesSkipped)
	for _, warning := range r.Warnings {
		fmt.Fprintf(&text, "Warning: %s\n", warning)
	}
	_, err := io.WriteString(w, text.String())
	return err
}
