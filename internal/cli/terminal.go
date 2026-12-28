//go:build linux || darwin

package cli

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

func termios(file *os.File, op uintptr, state *syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), op, uintptr(unsafe.Pointer(state)))
	if errno != 0 {
		return errno
	}
	return nil
}

func isTerminal(in io.Reader) bool {
	file, ok := in.(*os.File)
	return ok && termios(file, getTermios, &syscall.Termios{}) == nil
}

func readToken(e *env) (key string, err error) {
	if file, ok := e.io.In.(*os.File); ok {
		var original syscall.Termios
		switch err := termios(file, getTermios, &original); err {
		case nil:
			hidden := original
			hidden.Lflag &^= syscall.ECHO | syscall.ECHONL
			if err := termios(file, setTermios, &hidden); err != nil {
				return "", fmt.Errorf("disable terminal echo: %w", err)
			}
			defer func() {
				if restore := termios(file, setTermios, &original); restore != nil {
					err = fmt.Errorf("restore terminal echo: %w", restore)
				}
				fmt.Fprintln(e.io.Err)
			}()
			fmt.Fprint(e.io.Err, "Create an API key in your dashboard (/app/developers)\nAPI key (input hidden): ")
		case syscall.ENOTTY:
			// Read the pipe without a prompt.
		default:
			return "", fmt.Errorf("inspect terminal: %w", err)
		}
	}
	return readTokenLine(e)
}
