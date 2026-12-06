package app

import (
	"strings"

	"github.com/wdphoto/cardBot/analyze"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/detect"
	"github.com/wdphoto/cardBot/dotfile"
	"github.com/wdphoto/cardBot/fsutil"
	"github.com/wdphoto/cardBot/term"
)

// printCardHeader renders the shared header lines used by both printCardInfo
// and printInvalidCardInfo: Status, Path, Storage, Gear. Status comes from
// the on-card receipt; the menu uses copiedModes for this session instead.
func (a *App) printCardHeader(card *detect.Card, bodies, lenses []string) {
	var status dotfile.Status
	if card.Source != nil {
		status = dotfile.ReadSource(card.Source)
	} else {
		status = dotfile.Read(card.Path)
	}
	a.ui.Printf("  Status:   %s\n", dotfile.FormatStatus(status))
	if status.Copied {
		a.ui.Println("            Historical record only; current files may not be backed up.")
	}
	a.ui.Printf("  Path:     %s\n", card.Path)
	var pct int64
	if card.TotalBytes > 0 {
		pct = (card.UsedBytes * 100) / card.TotalBytes
	}
	a.ui.Printf("  Storage:  %s / %s (%d%%)\n",
		fsutil.FormatBytes(card.UsedBytes),
		fsutil.FormatBytes(card.TotalBytes),
		pct)

	// Gear: body and lens lines, all in brand color.
	bodyLine := strings.Join(bodies, ", ")
	if bodyLine == "" {
		bodyLine = card.Brand
	}
	color, reset := "", ""
	if a.ui.ColorEnabled() {
		color = term.BrandColor(card.Brand)
		reset = term.Reset
	}
	a.ui.Printf("  Gear:     %s%s%s\n", color, bodyLine, reset)
	for _, lens := range lenses {
		a.ui.Printf("            %s%s%s\n", color, lens, reset)
	}
}

func (a *App) printCardInfo(card *detect.Card, result *analyze.Result) {
	var bodies, lenses []string
	if result != nil {
		bodies = result.Bodies
		lenses = result.Lenses
	}
	a.printCardHeader(card, bodies, lenses)

	if result != nil && result.Starred > 0 {
		a.ui.Printf("  Starred:  %s\n", term.FormatCount(result.Starred))
	}

	if result != nil && result.FileCount > 0 {
		// Find max file count width for alignment.
		maxCount := 0
		for _, g := range result.Groups {
			if g.FileCount > maxCount {
				maxCount = g.FileCount
			}
		}
		countWidth := len(term.FormatCount(maxCount))

		for i, g := range result.Groups {
			if i == 0 {
				a.ui.Printf("  Content:  ")
			} else {
				a.ui.Printf("            ")
			}
			a.ui.Printf("%s   %10s   %*s   %s\n",
				g.Date,
				fsutil.FormatBytes(g.Size),
				countWidth,
				term.FormatCount(g.FileCount),
				strings.Join(g.Extensions, ", "))
		}
		a.ui.Println()
		a.ui.Printf("  Total:    %s photos, %s videos, %s\n", term.FormatCount(result.PhotoCount), term.FormatCount(result.VideoCount), fsutil.FormatBytes(result.TotalSize))
	} else {
		a.ui.Println("  Content:  (empty)")
	}

	// Print config info (moved from startup, cleaner format)
	a.ui.Println()
	a.ui.Printf("  Copy to:  %s\n", config.ContractPath(a.cfg.Destination.Path))
	a.ui.Printf("  Naming:   %s\n", NamingModeLabel(a.cfg.Naming.Mode))

	if a.dryRun {
		a.ui.Println("  Mode:     dry-run (no files will be copied)")
	}

	a.mu.Lock()
	queueLen := len(a.cardQueue)
	a.mu.Unlock()

	if queueLen > 0 {
		plural := ""
		if queueLen > 1 {
			plural = "s"
		}
		a.ui.Printf("  Queue:    %d card%s waiting\n", queueLen, plural)
	}

	a.ui.Println()
	a.printPrompt()
}

// printInvalidCardInfo shows basic card info when a card has no DCIM directory.
func (a *App) printInvalidCardInfo(card *detect.Card) {
	a.ui.Println()
	a.printCardHeader(card, nil, nil)
	a.ui.Printf("  Content:  (no DCIM — not a camera card)\n")
	a.ui.Println()
	a.printPrompt()
}

func (a *App) printPrompt() {
	a.mu.Lock()
	invalid := a.cardInvalid
	copiedAll := a.copiedModes["all"]
	a.mu.Unlock()

	a.ui.Print(promptText(invalid, copiedAll))
}

// showHelp prints all available commands.
func (a *App) showHelp() {
	a.ui.Println()
	a.ui.Println("  Commands:")
	a.ui.Println("  [a]  Copy All        copy all files to destination")
	a.ui.Println("  [s]  Copy Selects    copy starred/picked files only")
	a.ui.Println("  [p]  Copy Photos     copy photos only")
	a.ui.Println("  [v]  Copy Videos     copy videos only")
	a.ui.Println("  [t]  Copy Today      copy today's photos")
	a.ui.Println("  [y]  Copy Yesterday  copy yesterday's photos")
	a.ui.Println("  [e]  Eject           safely eject this card")
	a.ui.Println("  [x]  Exit            skip this card, move to next")
	a.ui.Println("  [i]  Card Info       show hardware details")
	a.ui.Println("  [\\]  Cancel Copy     cancel the copy in progress")
	a.ui.Println("  [?]  Help            show this help")
	a.ui.Println()
}

// showHardwareInfo displays hardware details for the current card.
func (a *App) showHardwareInfo(card *detect.Card) {
	a.ui.Println()
	hw := card.HW()
	if hw == nil {
		a.ui.Println("Hardware info unavailable")
		a.ui.Println()
		a.printPrompt()
		return
	}
	a.ui.Println(detect.FormatHardwareInfo(hw))
	a.ui.Println()
	a.printPrompt()
}
