package term

import (
	"bufio"
	"context"
)

// ReadLine allows an interrupted setup to return without accepting a default.
// A generic Reader cannot be forcibly interrupted; an outstanding terminal
// read may remain blocked until input/EOF or process exit. The buffered result
// lets that reader finish without a waiting receiver. Callers must not start
// another read on the same reader after cancellation.
func ReadLine(ctx context.Context, in *bufio.Reader) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type answer struct {
		line string
		err  error
	}
	ready := make(chan answer, 1)
	go func() {
		line, err := in.ReadString('\n')
		ready <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case a := <-ready:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return a.line, a.err
	}
}
