package cardcopy

import (
	"context"
	"errors"
	"fmt"

	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
)

// Completion describes the history effect of a successful, real execution.
// An advisory receipt failure does not undo accounted destination files.
type Completion struct {
	ReceiptState string
	Warning      string
	Empty        bool
}

// Complete must be called only for a successful real execution, never for
// previews or partial failures. The caller owns the operation context through
// receipt publication. A successful rename is not rolled back on a late signal.
func Complete(ctx context.Context, result *Result, opts dotfile.WriteOptions, write func(context.Context, dotfile.WriteOptions) error) (Completion, error) {
	c := Completion{ReceiptState: "not_written"}
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if result == nil {
		return c, fmt.Errorf("copy returned no result")
	}
	if result.DryRun {
		return c, fmt.Errorf("preview cannot complete an ingest")
	}
	if opts.Source == nil {
		return c, fmt.Errorf("acquired source required for ingest completion")
	}
	if err := opts.Source.Check(); err != nil {
		return c, err
	}
	if result.FilesCopied+result.FilesSkipped == 0 {
		c.Empty = true
		return c, nil
	}
	opts.FilesCopied = result.FilesCopied + result.FilesSkipped
	opts.BytesCopied = result.BytesCopied + result.BytesSkipped
	opts.Verified = true
	opts.VerificationMethod = result.VerifyMethod
	if err := write(ctx, opts); err != nil {
		if errors.Is(err, fsutil.ErrSourceChanged) {
			return c, err
		}
		if ctx.Err() != nil {
			return c, ctx.Err()
		}
		if err := opts.Source.Check(); err != nil {
			return c, err
		}
		c.ReceiptState = "warning"
		c.Warning = err.Error()
		return c, nil
	}
	c.ReceiptState = "written"
	return c, nil
}
