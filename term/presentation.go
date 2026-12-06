package term

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/briandowns/spinner"
)

// Style is the rendering policy for one stream, not the whole process.
// Plain mode also disables terminal redraw controls.
type Style struct {
	Color   bool
	Animate bool
}

func StyleFor(tty, preferColor, noColor, unattended bool) Style {
	terminal := os.Getenv("TERM")
	color := tty && preferColor && !noColor && os.Getenv("NO_COLOR") == "" && terminal != "" && !strings.EqualFold(terminal, "dumb")
	return Style{Color: color, Animate: color && !unattended}
}

// Presentation serializes UI writes from the session and its workers. A nil
// presentation is silent, for callers that only consume session events.
// CLI callers use the diagnostic stream, never the requested-data writer.
type Presentation struct {
	writer io.Writer
	style  Style
	mu     sync.Mutex
}

func NewPresentation(w io.Writer, style Style) *Presentation {
	return &Presentation{writer: w, style: style}
}

func (p *Presentation) Write(b []byte) (int, error) {
	if p == nil || p.writer == nil {
		return len(b), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writer.Write(b)
}

func (p *Presentation) Printf(format string, args ...any) { fmt.Fprintf(p, format, args...) }
func (p *Presentation) Println(args ...any)               { fmt.Fprintln(p, args...) }
func (p *Presentation) Print(args ...any)                 { fmt.Fprint(p, args...) }

func (p *Presentation) ColorEnabled() bool { return p != nil && p.style.Color }
func (p *Presentation) Animated() bool     { return p.ColorEnabled() && p.style.Animate }

func (p *Presentation) Timestamp(ts string) string {
	if p.ColorEnabled() {
		return DimTS(ts)
	}
	return "[" + ts + "]"
}

// Redraw is in-place progress, deliberately silent in plain/unattended mode.
func (p *Presentation) Redraw(format string, args ...any) {
	if p.Animated() {
		p.Printf("\r"+format, args...)
	}
}

func (p *Presentation) CompleteLine(format string, args ...any) {
	if p.Animated() {
		p.Printf("\r"+format+"\033[K\n", args...)
		return
	}
	p.Printf(format+"\n", args...)
}

// StartSpinner only hands a real terminal file to the spinner library. An
// injected writer, pipe, or disabled style cannot start cursor controls.
func (p *Presentation) StartSpinner(prefix string) *spinner.Spinner {
	if !p.Animated() {
		return nil
	}
	f, ok := p.writer.(*os.File)
	if !ok || !isTerminal(f) {
		return nil
	}
	s := spinner.New(spinner.CharSets[9], 100*time.Millisecond, spinner.WithWriterFile(f))
	s.Prefix = prefix
	s.Start()
	return s
}
