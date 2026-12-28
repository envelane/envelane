//go:build !linux && !darwin

package cli

import (
	"io"
	"os"
)

func isTerminal(in io.Reader) bool {
	file, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	// Fail closed if the input cannot be identified as a pipe or regular file.
	return err != nil || info.Mode()&os.ModeCharDevice != 0
}

func readToken(e *env) (string, error) {
	if isTerminal(e.io.In) {
		return "", usagef("hidden input is unavailable on this platform. Run envelane auth login for browser login, pipe a key into envelane auth login --with-token, or use --api-key")
	}
	return readTokenLine(e)
}
