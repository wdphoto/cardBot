package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/term"
)

// SetupPrompter reads setup answers from a shared buffered input stream.
// Reusing one reader prevents buffered read-ahead from consuming subsequent answers.
type SetupPrompter struct {
	ctx    context.Context
	reader *bufio.Reader
	out    io.Writer
}

// NewSetupPrompter creates a setup prompter with shared input/output.
func NewSetupPrompter(ctx context.Context, in io.Reader, out io.Writer) *SetupPrompter {
	if in == nil {
		in = strings.NewReader("")
	}
	if out == nil {
		out = io.Discard
	}
	return &SetupPrompter{ctx: ctx, reader: bufio.NewReader(in), out: out}
}

func (p *SetupPrompter) PromptNamingMode(defaultMode string) (string, error) {
	return promptNamingModeReader(p.ctx, p.reader, p.out, defaultMode)
}

// RunSetup executes first-time/--setup prompts and persists config.
// Setup currently prompts only destination and naming. Existing daemon settings
// are preserved as-is. The caller in cmd/setup.go checks whether the saved
// file can be replaced and syncs the login job only after a successful save.
func RunSetup(
	ctx context.Context,
	cfg *config.Config,
	cfgPath string,
	promptDestinationFn func(string) (string, error),
	promptNamingFn func(string) (string, error),
) error {
	if cfg == nil {
		return fmt.Errorf("config is required")
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	dest, err := promptDestinationFn(cfg.Destination.Path)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	naming, err := promptNamingFn(cfg.Naming.Mode)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Gather both accepted answers before changing either saved or in-memory
	// settings. A failed save leaves the caller's effective config intact.
	next := *cfg
	next.Destination.Path = config.ContractPath(dest)
	next.Naming.Mode = config.NormalizeNamingMode(naming)
	if cfgPath != "" {
		if err := config.Save(&next, cfgPath); err != nil {
			return err
		}
	}
	*cfg = next
	return nil
}

func promptNamingModeReader(ctx context.Context, reader *bufio.Reader, out io.Writer, defaultMode string) (string, error) {
	mode := config.NormalizeNamingMode(defaultMode)

	for {
		fmt.Fprintln(out, "────────────────────────────────────────")
		fmt.Fprintln(out, "File Naming")
		fmt.Fprintln(out, "────────────────────────────────────────")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Camera filenames reset every 10,000 shots.")
		fmt.Fprintln(out, "Timestamp names stay stable across selective copies of the same card.")
		fmt.Fprintln(out, "If another ingest would reuse a name, cardBot stops without overwriting it.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "[1] Keep camera filenames")
		fmt.Fprintln(out, "    DSC_0001.NEF, DSC_0002.NEF ...")
		fmt.Fprintln(out, "    Use if you rely on camera numbering.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "[2] Timestamp + sequence")
		fmt.Fprintln(out, "    260314T143052_0001.NEF, _0002.NEF ...")
		fmt.Fprintln(out, "    Use for chronological order with stable per-card sequences.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "You can change this later with cardbot --setup.")
		fmt.Fprintln(out)
		fmt.Fprintf(out, "Choice [%s]: ", namingChoiceDefault(mode))

		line, err := term.ReadLine(ctx, reader)
		if err != nil {
			fmt.Fprintln(out)
			return "", fmt.Errorf("setup cancelled: %w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			fmt.Fprintf(out, "Naming set to: %s\n", NamingModeLabel(mode))
			return mode, nil
		}

		if chosen, ok := parseNamingChoice(line); ok {
			fmt.Fprintf(out, "Naming set to: %s\n", NamingModeLabel(chosen))
			return chosen, nil
		}

		fmt.Fprintln(out, "Please enter 1 or 2.")
		fmt.Fprintln(out)
	}
}

func parseNamingChoice(input string) (string, bool) {
	switch strings.TrimSpace(strings.ToLower(input)) {
	case "1", "o", "original":
		return config.NamingOriginal, true
	case "2", "t", "timestamp":
		return config.NamingTimestamp, true
	default:
		return "", false
	}
}

func namingChoiceDefault(mode string) string {
	if config.NormalizeNamingMode(mode) == config.NamingTimestamp {
		return "2"
	}
	return "1"
}

// NamingModeLabel returns a human-readable label for a naming mode.
func NamingModeLabel(mode string) string {
	if config.NormalizeNamingMode(mode) == config.NamingTimestamp {
		return "Timestamp + sequence"
	}
	return "Camera original"
}
