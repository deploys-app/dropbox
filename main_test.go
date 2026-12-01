package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestLoadSignKey(t *testing.T) {
	got, err := loadSignKey("test-sign-key")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "test-sign-key" {
		t.Fatalf("key = %q", got)
	}

	if _, err := loadSignKey(""); !errors.Is(err, errEmptySignKey) {
		t.Fatalf("empty key err = %v", err)
	}
}

func TestMainRefusesEmptySignKey(t *testing.T) {
	if os.Getenv("DROPBOX_RUN_MAIN") == "1" {
		main()
		return
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMainRefusesEmptySignKey$")
	cmd.Env = []string{
		"DROPBOX_RUN_MAIN=1",
		"SIGN_KEY=",
		"PATH=" + os.Getenv("PATH"),
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("started with an empty sign_key\n%s", out)
	}
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("exit: %v\n%s", err, out)
	}
	if exitErr.ExitCode() != 1 {
		t.Fatalf("exit code %d\n%s", exitErr.ExitCode(), out)
	}
	if !bytes.Contains(out, []byte("sign_key is empty")) {
		t.Fatalf("log does not refuse the empty key:\n%s", out)
	}
}
