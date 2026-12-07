package instance

import "testing"

func TestWatcherRoleWithLinuxBasenameComm(t *testing.T) {
	const exe = "/fixture/A B/cardbot"
	run := func(name string, args ...string) ([]byte, error) {
		if name == "pgrep" {
			return []byte("42\n"), nil
		}
		if args[len(args)-1] == "comm=" {
			return []byte("cardbot\n"), nil
		}
		return []byte(exe + " daemon run\n"), nil
	}
	resolve := func(pid int) (string, error) {
		if pid != 42 {
			t.Fatalf("unexpected PID %d", pid)
		}
		return exe, nil
	}
	if got, err := hasOtherInteractiveProcessWithResolver("cardbot", 1, run, resolve); err != nil || got {
		t.Fatalf("Linux watcher treated as foreground: %v %v", got, err)
	}
	if got, err := watcherMatchesWithResolver(42, "cardbot", run, resolve); err != nil || !got {
		t.Fatalf("Linux watcher match: %v %v", got, err)
	}
}

func TestWatcherRoleWithSpacedExecutable(t *testing.T) {
	const exe = "/fixture/A B/cardbot"
	run := func(name string, args ...string) ([]byte, error) {
		if name == "pgrep" {
			return []byte("42\n"), nil
		}
		switch args[len(args)-1] {
		case "comm=":
			return []byte(exe + "\n"), nil
		default:
			return []byte(exe + " daemon run\n"), nil
		}
	}
	if got, err := hasOtherInteractiveProcessWithRunner("cardbot", 1, run); err != nil || got {
		t.Fatalf("watcher treated as foreground: %v %v", got, err)
	}
	if got, err := watcherMatchesWithRunner(42, "cardbot", run); err != nil || !got {
		t.Fatalf("watcher match: %v %v", got, err)
	}
}

func TestOtherInteractiveDaemonRole(t *testing.T) {
	for _, tc := range []struct {
		line        string
		interactive bool
	}{
		{"/usr/local/bin/cardbot daemon run", false},
		{"/usr/local/bin/cardbot --daemon", false},
		{"/usr/local/bin/cardbot --daemon=false", true},
		{"/usr/local/bin/cardbot --dest /fixture/--daemon", true},
		{"/usr/local/bin/cardbot --dest /fixture directory --daemon", true},
		{"/usr/local/bin/cardbot --dest=/fixture --daemon", true},
		{"/usr/local/bin/cardbot -- --daemon", true},
		{"/usr/local/bin/cardbot --timeout 5m daemon run", false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			got, err := hasOtherInteractiveProcessWithRunner("cardbot", 1, func(name string, args ...string) ([]byte, error) {
				if name == "pgrep" {
					return []byte("123\n"), nil
				}
				return []byte(tc.line + "\n"), nil
			})
			if err != nil || got != tc.interactive {
				t.Fatalf("interactive=%v err=%v; want %v", got, err, tc.interactive)
			}
		})
	}
}
