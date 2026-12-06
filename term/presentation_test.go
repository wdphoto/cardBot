package term

import (
	"bytes"
	"strings"
	"testing"
)

func TestStyleUsesEachStreamIndependently(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	for mask := 0; mask < 8; mask++ {
		caps := Capabilities{Stdin: mask&1 != 0, Stdout: mask&2 != 0, Stderr: mask&4 != 0}
		out := StyleFor(caps.Stdout, true, false, false)
		err := StyleFor(caps.Stderr, true, false, !caps.Stdin)
		if out.Color != caps.Stdout || err.Color != caps.Stderr || err.Animate != (caps.Stderr && caps.Stdin) {
			t.Fatalf("caps=%+v stdout=%+v stderr=%+v", caps, out, err)
		}
	}
}

func TestPresentationPlainAndColor(t *testing.T) {
	for _, colored := range []bool{false, true} {
		var buf bytes.Buffer
		p := NewPresentation(&buf, Style{Color: colored, Animate: colored})
		p.Printf("%s Starting\n", p.Timestamp("2026-01-01T00:00:00"))
		p.Redraw("progress")
		p.CompleteLine("%s ready ✓", "card")
		if p.StartSpinner("not a terminal file") != nil {
			t.Fatal("spinner started on an injected non-terminal writer")
		}
		got := buf.String()
		if strings.Contains(got, "\x1b") != colored || strings.Contains(got, "\r") != colored || !strings.Contains(got, "card ready ✓") {
			t.Fatalf("colored=%v output=%q", colored, got)
		}
		if !colored && got != "[2026-01-01T00:00:00] Starting\ncard ready ✓\n" {
			t.Fatalf("plain output=%q", got)
		}
	}
}
