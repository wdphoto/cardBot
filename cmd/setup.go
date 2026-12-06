package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/pick"
	"github.com/wdphoto/cardBot/term"
)

func promptDestinationWithIO(ctx context.Context, defaultPath string, in *bufio.Reader, out io.Writer, folder func(context.Context, string) (string, error)) (string, error) {
	fmt.Fprintln(out, "Welcome to cardBot!")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Where should cardBot copy your work? (Setup saves these settings.)")
	fmt.Fprintln(out)

	expanded, err := config.ExpandPath(defaultPath)
	if err != nil {
		expanded = defaultPath
	}

	picked, err := folder(ctx, expanded)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(err, pick.ErrCancelled) || (err == nil && picked == "") {
		return "", pick.ErrCancelled
	}
	if err == nil {
		fmt.Fprintf(out, "Destination: %s\n", picked)
		return picked, nil
	}

	// A picker that is unavailable may fall back to text input. Cancelling
	// the picker is an explicit decision to stop, not a request to fall back.
	return promptDestinationReadlineIO(ctx, expanded, in, out)
}

func promptDestinationReadlineIO(ctx context.Context, defaultPath string, in *bufio.Reader, out io.Writer) (string, error) {
	fmt.Fprintf(out, "Destination [%s]: ", defaultPath)
	line, err := term.ReadLine(ctx, in)
	if err != nil {
		return "", fmt.Errorf("setup cancelled: %w", err)
	}
	// An entered blank line accepts the default; EOF does not. Strip only
	// the line terminator so meaningful whitespace in paths is preserved.
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if strings.TrimSpace(line) == "" {
		return defaultPath, nil
	}
	return line, nil
}

// persistSetup saves the answers before touching the login job. A failed
// save or cancelled prompt must not change what launchd starts at login.
func persistSetup(ctx context.Context, cfg *config.Config, path string, status config.LoadStatus, destination, naming func(string) (string, error), syncLogin func(*config.Config), out io.Writer) error {
	if path == "" || (status != config.LoadValid && status != config.LoadMissing) {
		return fmt.Errorf("refusing setup: config at %q is not known to be valid or missing; repair it first", path)
	}
	if err := app.RunSetup(ctx, cfg, path, destination, naming); err != nil {
		return fmt.Errorf("setup not saved: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	syncLogin(cfg)
	fprintSetupSummary(out, cfg)
	fmt.Fprintln(out)
	return nil
}

func fprintSetupSummary(w io.Writer, cfg *config.Config) {
	if cfg == nil {
		return
	}

	fmt.Fprintln(w, "Setup saved.")
	fmt.Fprintln(w, "- Destination:", cfg.Destination.Path)
	fmt.Fprintln(w, "- Naming mode:", app.NamingModeLabel(cfg.Naming.Mode))
	fmt.Fprintln(w, "Tip: run `cardbot --setup` anytime to change these settings.")
}
