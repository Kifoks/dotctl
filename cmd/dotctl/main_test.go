package main

import (
	"os"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
)

// TestMain lets testscript re-execute this test binary as the dotctl command.
func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"dotctl": func() { os.Exit(run()) },
	})
}

// TestScripts runs the command-level .txtar suites in testdata/scripts.
func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "../../testdata/scripts",
	})
}
