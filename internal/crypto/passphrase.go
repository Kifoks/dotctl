package crypto

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// ErrNoPassword means passphrase mode was requested but no password could be
// obtained from the environment or an interactive prompt.
var ErrNoPassword = errors.New("crypto: no passphrase available")

// ReadPassword asks for the master passphrase.
//
// When in is a terminal, echo is disabled and the password is typed blind.
// Otherwise one line is read from in, which keeps pipes and tests usable
// without weakening the terminal path. The prompt goes to out (stderr in the
// CLI) so the password never appears in command output.
func ReadPassword(in io.Reader, out io.Writer, prompt string) (string, error) {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = io.Discard
	}
	if prompt == "" {
		prompt = "Master password: "
	}

	var (
		raw []byte
		err error
	)
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		// ReadPassword writes no newline of its own.
		_, _ = fmt.Fprint(out, prompt)
		raw, err = term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(out)
		if err != nil {
			return "", fmt.Errorf("%w: read terminal: %v", ErrNoPassword, err)
		}
	} else {
		_, _ = fmt.Fprint(out, prompt)
		line, rerr := bufio.NewReader(in).ReadString('\n')
		if rerr != nil && line == "" {
			if errors.Is(rerr, io.EOF) {
				return "", fmt.Errorf("%w: stdin closed", ErrNoPassword)
			}
			return "", fmt.Errorf("%w: %v", ErrNoPassword, rerr)
		}
		raw = []byte(strings.TrimRight(line, "\r\n"))
	}

	if len(raw) == 0 {
		zero(raw)
		return "", fmt.Errorf("%w: empty password", ErrNoPassword)
	}
	password := string(raw)
	zero(raw)
	return password, nil
}
