package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func pseudoTerminal(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close() })
	var number uint32
	for _, op := range []uintptr{syscall.TIOCSPTLCK, syscall.TIOCGPTN} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), op, uintptr(unsafe.Pointer(&number))); errno != 0 {
			t.Fatal(errno)
		}
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

func TestHiddenToken(t *testing.T) {
	for _, action := range []string{"enter", "cancel"} {
		t.Run(action, func(t *testing.T) {
			master, slave := pseudoTerminal(t)
			state := func() syscall.Termios {
				var s syscall.Termios
				if err := termios(slave, getTermios, &s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := state()
			if before.Lflag&syscall.ECHO == 0 {
				t.Fatal("expected echo on before login")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r, w := io.Pipe()
			defer r.Close()
			done := make(chan error, 1)
			go func() {
				key, err := readToken(&env{ctx: ctx, io: IO{In: slave, Err: w}})
				if action == "enter" && key != "pasted-key" {
					err = fmt.Errorf("wrong token")
				}
				w.Close()
				done <- err
			}()
			prompt := "Create an API key in your dashboard (/app/developers)\nAPI key (input hidden): "
			buf := make([]byte, len(prompt))
			if _, err := io.ReadFull(r, buf); err != nil {
				t.Fatal(err)
			}
			wantEqual(t, string(buf), prompt)
			if state().Lflag&syscall.ECHO != 0 {
				t.Fatal("terminal still echoes")
			}
			var expected error
			if action == "cancel" {
				cancel()
				expected = context.Canceled
			} else if _, err := master.WriteString("pasted-key\n"); err != nil {
				t.Fatal(err)
			}
			suffix, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			wantEqual(t, string(suffix), "\n")
			wantEqual(t, <-done, expected)
			wantEqual(t, state(), before)
			if action == "cancel" {
				master.WriteString("\n")
			}
		})
	}
}

func TestInteractiveDeviceLogin(t *testing.T) {
	_, slave := pseudoTerminal(t)
	f := newFake(t, map[string][]reply{
		deviceStart: {{201, challengeJSON}},
		devicePoll:  {{200, deviceApprovalJSON}},
	})
	t.Setenv("ENVELANE_API_KEY", "")
	path := mockBrowser(t)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"auth", "login"}, IO{In: slave, Out: &stdout, Err: &stderr})
	wantEqual(t, code, ExitOK)
	marker, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, string(marker), deviceURL)
	if !strings.Contains(stdout.String(), "Acme (envl_prefix)") || strings.Contains(stdout.String(), "secret") {
		t.Fatalf("login output %s", stdout.String())
	}
	wantEqual(t, f.count(), 2)
}

func TestCancelDeviceLogin(t *testing.T) {
	f := newFake(t, map[string][]reply{deviceStart: {{201, challengeJSON}}})
	t.Setenv("ENVELANE_API_KEY", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan int, 1)
	go func() {
		code := Run(ctx, []string{"auth", "login", "--no-browser"}, IO{In: strings.NewReader(""), Err: w, Out: io.Discard})
		w.Close()
		done <- code
	}()
	buf := make([]byte, len("Code: ABCD-EFGH\nURL: "+deviceURL+"\n"))
	if _, err := io.ReadFull(r, buf); err != nil {
		t.Fatal(err)
	}
	cancel()
	result, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		wantEqual(t, code, ExitError)
	case <-time.After(time.Second):
		t.Fatal("login did not cancel")
	}
	wantEqual(t, string(result), "envelane: login canceled\n")
	wantEqual(t, f.only().Line, deviceStart)
}
