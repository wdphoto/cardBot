package term

import (
	"io"

	xterm "golang.org/x/term"
)

// Capabilities describes the actual streams of one invocation, independently.
// A redirected stdout says nothing about whether prompts on stderr are usable.
type Capabilities struct {
	Stdin  bool
	Stdout bool
	Stderr bool
}

func Detect(in io.Reader, out, errOut io.Writer) Capabilities {
	return Capabilities{Stdin: isTerminal(in), Stdout: isTerminal(out), Stderr: isTerminal(errOut)}
}

func isTerminal(stream any) bool {
	f, ok := stream.(interface{ Fd() uintptr })
	return ok && xterm.IsTerminal(int(f.Fd()))
}
