package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/wdphoto/cardBot/term"
)

func TestInteractionMatrix(t *testing.T) {
	t.Setenv("CI", "")
	for mask := 0; mask < 8; mask++ {
		caps := term.Capabilities{Stdin: mask&1 != 0, Stdout: mask&2 != 0, Stderr: mask&4 != 0}
		for _, args := range [][]string{nil, {"--setup"}, {"--dry-run"}, {"/fixture/card"}} {
			t.Run(fmt.Sprintf("streams%d/%s", mask, strings.Join(args, " ")), func(t *testing.T) {
				wantStart := caps.Stdin && caps.Stderr
				calls := 0
				var out, errs bytes.Buffer
				root := newRootCommand(BuildInfo{}, rootRuntime{
					detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities { return caps },
					start: func(_ context.Context, _ BuildInfo, _ *viper.Viper, _ *pflag.FlagSet, _ interactiveOptions, streams commandStreams) int {
						calls++
						if streams.capabilities != caps || streams.out != &out || streams.errOut != &errs {
							t.Fatal("invocation streams lost")
						}
						return 0
					},
				})
				root.SetArgs(append([]string{}, args...))
				root.SetIn(strings.NewReader(""))
				root.SetOut(&out)
				root.SetErr(&errs)
				err := root.Execute()
				if wantStart {
					if err != nil || calls != 1 {
						t.Fatalf("calls=%d err=%v, want session", calls, err)
					}
					return
				}
				if calls != 0 {
					t.Fatal("unusable terminal reached stateful startup")
				}
				if len(args) == 0 {
					if err != nil || !strings.Contains(out.String(), "Usage:") {
						t.Fatalf("bare invocation: out=%q err=%v", out.String(), err)
					}
				} else {
					requireUsageError(t, err)
				}
			})
		}
	}
}

func TestInteractionOverrides(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ci        string
		caps      term.Capabilities
		args      []string
		wantStart bool
		wantUsage bool
	}{
		{"CI bare", "true", term.Capabilities{Stdin: true, Stderr: true}, nil, false, false},
		{"CI target", "TRUE", term.Capabilities{Stdin: true, Stderr: true}, []string{"/fixture/card"}, false, true},
		{"explicit CI terminal", "1", term.Capabilities{Stdin: true, Stderr: true}, []string{"--interactive"}, true, false},
		{"explicit needs actual tty", "", term.Capabilities{Stderr: true}, []string{"--interactive"}, false, true},
		{"no input bare", "", term.Capabilities{Stdin: true, Stderr: true}, []string{"--no-input"}, false, false},
		{"no input setup", "", term.Capabilities{Stdin: true, Stderr: true}, []string{"--no-input", "--setup"}, false, true},
		{"contradictory", "", term.Capabilities{Stdin: true, Stderr: true}, []string{"--no-input", "--interactive"}, false, true},
		{"daemon headless", "true", term.Capabilities{}, []string{"--daemon", "--no-input"}, true, false},
		{"daemon interactive", "", term.Capabilities{Stdin: true, Stderr: true}, []string{"--daemon", "--interactive"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CI", tc.ci)
			started := false
			root := newRootCommand(BuildInfo{}, rootRuntime{
				detect: func(io.Reader, io.Writer, io.Writer) term.Capabilities { return tc.caps },
				start: func(context.Context, BuildInfo, *viper.Viper, *pflag.FlagSet, interactiveOptions, commandStreams) int {
					started = true
					return 0
				},
			})
			root.SetArgs(append([]string{}, tc.args...))
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			err := root.Execute()
			if tc.wantUsage {
				requireUsageError(t, err)
			} else if err != nil {
				t.Fatal(err)
			}
			if started != tc.wantStart {
				t.Fatalf("started=%v want %v", started, tc.wantStart)
			}
		})
	}
}
