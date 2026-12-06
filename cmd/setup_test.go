package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/wdphoto/cardBot/app"
	"github.com/wdphoto/cardBot/config"
	"github.com/wdphoto/cardBot/pick"
)

func TestPromptDestinationReadlineIO_UsesProvidedReader(t *testing.T) {
	t.Parallel()
	in := bufio.NewReader(strings.NewReader("~/Pictures/Ingest\n"))
	var out bytes.Buffer
	got, err := promptDestinationReadlineIO(context.Background(), "~/Pictures/cardBot", in, &out)
	if err != nil || got != "~/Pictures/Ingest" || !strings.Contains(out.String(), "Destination [~/Pictures/cardBot]:") {
		t.Fatalf("destination=%q err=%v out=%q", got, err, out.String())
	}
}

func TestPromptDestinationReadlineIO_WhitespaceSemantics(t *testing.T) {
	t.Parallel()
	const def = "~Default"
	for _, tt := range []struct {
		name, input, want string
		wantEOF           bool
	}{
		{"empty EOF", "", "", true},
		{"whitespace-only LF", "   \n", def, false},
		{"whitespace-only CRLF", "   \r\n", def, false},
		{"ordinary path EOF", "/pics/Client", "", true},
		{"leading-space LF", "/pics/ Client\n", "/pics/ Client", false},
		{"trailing-space EOF", "/pics/Client ", "", true},
		{"trailing-space LF", "/pics/Client \n", "/pics/Client ", false},
		{"trailing-space CRLF", "/pics/Client \r\n", "/pics/Client ", false},
		{"literal CR at EOF", "/pics/Client\r", "", true},
		{"entered default", "\n", def, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := promptDestinationReadlineIO(context.Background(), def, bufio.NewReader(strings.NewReader(tt.input)), io.Discard)
			if got != tt.want || errors.Is(err, io.EOF) != tt.wantEOF || (!tt.wantEOF && err != nil) {
				t.Fatalf("destination=%q err=%v, want %q EOF=%v", got, err, tt.want, tt.wantEOF)
			}
		})
	}
}

func TestSetupInput_SequentialAcrossDestinationAndPrompts(t *testing.T) {
	t.Parallel()
	in := bufio.NewReader(strings.NewReader("~/Pictures/Ingest\n2\n"))
	var out bytes.Buffer
	dest, err := promptDestinationReadlineIO(context.Background(), "~/Pictures/cardBot", in, &out)
	if err != nil || dest != "~/Pictures/Ingest" {
		t.Fatalf("destination=%q err=%v", dest, err)
	}
	prompter := app.NewSetupPrompter(context.Background(), in, &out)
	if mode, err := prompter.PromptNamingMode(config.NamingOriginal); err != nil || mode != config.NamingTimestamp {
		t.Fatalf("mode=%q err=%v", mode, err)
	}
}

func TestPickerCancellationDoesNotFallBack(t *testing.T) {
	var out bytes.Buffer
	in := bufio.NewReader(strings.NewReader("/should-not-be-read\n"))
	_, err := promptDestinationWithIO(context.Background(), "/default", in, &out,
		func(context.Context, string) (string, error) { return "", pick.ErrCancelled })
	if !errors.Is(err, pick.ErrCancelled) || strings.Contains(out.String(), "Destination [") {
		t.Fatalf("cancelled picker: err=%v out=%q", err, out.String())
	}
	if line, _ := in.ReadString('\n'); line != "/should-not-be-read\n" {
		t.Fatalf("cancel consumed input: %q", line)
	}
}

func TestUnavailablePickerFallsBackAndPreservesPath(t *testing.T) {
	in := bufio.NewReader(strings.NewReader("/fixture/Client \n"))
	got, err := promptDestinationWithIO(context.Background(), "/default", in, io.Discard,
		func(context.Context, string) (string, error) { return "", errors.New("picker unavailable") })
	if err != nil || got != "/fixture/Client " {
		t.Fatalf("fallback=%q err=%v", got, err)
	}
}
