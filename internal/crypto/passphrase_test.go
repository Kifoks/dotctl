package crypto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadPasswordReadsLineFromPipe(t *testing.T) {
	var out bytes.Buffer
	got, err := ReadPassword(strings.NewReader("hunter2\r\n"), &out, "Master password: ")
	if err != nil {
		t.Fatalf("ReadPassword: %v", err)
	}
	if got != "hunter2" {
		t.Fatalf("password = %q, want %q", got, "hunter2")
	}
	if !strings.Contains(out.String(), "Master password: ") {
		t.Fatalf("prompt missing from output %q", out.String())
	}
	if strings.Contains(out.String(), "hunter2") {
		t.Fatalf("password leaked into prompt output %q", out.String())
	}
}

func TestReadPasswordRejectsEmpty(t *testing.T) {
	_, err := ReadPassword(strings.NewReader("\n"), nil, "")
	if !errors.Is(err, ErrNoPassword) {
		t.Fatalf("err = %v, want ErrNoPassword", err)
	}
}

func TestReadPasswordRejectsClosedInput(t *testing.T) {
	_, err := ReadPassword(strings.NewReader(""), nil, "")
	if !errors.Is(err, ErrNoPassword) {
		t.Fatalf("err = %v, want ErrNoPassword", err)
	}
}
