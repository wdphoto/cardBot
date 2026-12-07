package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wdphoto/cardBot/cardcopy"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

// Counts are completed destination publications and revalidated skips,
// never in-flight bytes or merely planned work. The same report is retained
// as partial work if execution, completion or final result publication fails.
type copyReport struct {
	CardPath        string   `json:"card_path"`
	DestinationBase string   `json:"destination_base"`
	Selection       string   `json:"selection"`
	SelectionDate   string   `json:"selection_date"`
	NamingMode      string   `json:"naming_mode"`
	VerifyMode      string   `json:"verify_mode"`
	Status          string   `json:"status"`
	EmptyReason     string   `json:"empty_reason,omitempty"`
	FilesPlanned    int      `json:"files_planned"`
	FilesCopied     int      `json:"files_copied"`
	FilesSkipped    int      `json:"files_skipped"`
	BytesCopied     int64    `json:"bytes_copied"`
	BytesSkipped    int64    `json:"bytes_skipped"`
	ElapsedMS       int64    `json:"elapsed_ms"`
	ReceiptState    string   `json:"receipt_state"`
	Warnings        []string `json:"warnings"`
}

func runCopyExecution(cmd *cobra.Command, plan *cardcopy.Plan, source *fsutil.Source, selection cardcopy.Selection, version string, warnings []string) error {
	// Keep machine stderr available for a single error document. Plain human
	// progress is periodic and only on a terminal; no cursor state to restore.
	var progress cardcopy.ProgressFunc
	quiet, _ := cmd.Flags().GetBool("quiet")
	verbose, _ := cmd.Flags().GetBool("verbose")
	if !quiet && !jsonRequested(cmd) && (verbose || (!inCI() && term.Detect(cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()).Stderr)) {
		ui := commandPresentation(cmd)
		last := time.Now()
		lastFiles := -1
		progress = func(p cardcopy.Progress) {
			if (verbose && p.FilesDone != lastFiles) || time.Since(last) >= 2*time.Second || p.FilesDone == p.FilesTotal {
				ui.Println(cardcopy.FormatProgressLine(p))
				last = time.Now()
				lastFiles = p.FilesDone
			}
		}
	}
	r, err := executeCopy(cmd.Context(), plan, source, selection, version, warnings, progress, dotfile.WriteContext)
	recordCommittedWork(cmd.Context(), partialWork{Copy: &r})
	if err != nil {
		return err
	}
	return renderResult(cmd, r, func(w io.Writer) error { return writeCopyReport(w, r) })
}

func executeCopy(ctx context.Context, plan *cardcopy.Plan, source *fsutil.Source, selection cardcopy.Selection, version string, warnings []string, progress cardcopy.ProgressFunc, write func(context.Context, dotfile.WriteOptions) error) (copyReport, error) {
	r := copyReport{CardPath: plan.Options.CardPath, DestinationBase: plan.Options.DestBase, Selection: string(selection.Mode()), SelectionDate: selection.Date(), NamingMode: plan.Options.NamingMode, VerifyMode: plan.VerifyMethod, Status: "incomplete", FilesPlanned: len(plan.Files), ReceiptState: "not_written", Warnings: copyWarnings(plan, warnings)}
	result, err := cardcopy.Execute(ctx, plan, progress)
	if result != nil {
		r.FilesCopied = result.FilesCopied
		r.FilesSkipped = result.FilesSkipped
		r.BytesCopied = result.BytesCopied
		r.BytesSkipped = result.BytesSkipped
		r.ElapsedMS = result.Elapsed.Milliseconds()
		r.EmptyReason = result.EmptyReason
	}
	if err != nil {
		return r, fmt.Errorf("executing ingest: %w", err)
	}
	completion, err := cardcopy.Complete(ctx, result, dotfile.WriteOptions{Source: source, CardPath: r.CardPath, Destination: r.DestinationBase, Mode: r.Selection, SelectionDate: r.SelectionDate, CardbotVersion: version}, write)
	r.ReceiptState = completion.ReceiptState
	if err != nil {
		return r, fmt.Errorf("completing ingest: %w", err)
	}
	if completion.Warning != "" {
		r.Warnings = append(r.Warnings, "ingest completed, but could not save .cardbot on card: "+completion.Warning)
	}
	r.Status = "complete"
	if completion.Empty {
		r.Status = "empty"
	}
	return r, nil
}

func writeCopyReport(w io.Writer, r copyReport) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Ingest %s — card %q to %q\nSelection: %s", r.Status, r.CardPath, r.DestinationBase, r.Selection)
	if r.SelectionDate != "" {
		fmt.Fprintf(&text, " (%s)", r.SelectionDate)
	}
	fmt.Fprintf(&text, "\n%d of %d planned files accounted for: %d copied (%d bytes), %d skipped (%d bytes); %s verification\n", r.FilesCopied+r.FilesSkipped, r.FilesPlanned, r.FilesCopied, r.BytesCopied, r.FilesSkipped, r.BytesSkipped, r.VerifyMode)
	if r.Status == "empty" {
		if r.EmptyReason == "empty_card" {
			fmt.Fprintln(&text, "DCIM has no files to ingest.")
		} else {
			fmt.Fprintln(&text, "No files match selection.")
		}
	}
	fmt.Fprintf(&text, "Receipt: %s\n", r.ReceiptState)
	for _, warning := range r.Warnings {
		fmt.Fprintf(&text, "Warning: %s\n", warning)
	}
	_, err := io.WriteString(w, text.String())
	return err
}
