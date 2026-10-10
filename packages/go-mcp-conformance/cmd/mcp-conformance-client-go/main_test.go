package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestClientRunnerRejectsMissingCommandAndUnportedScenario(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "-command is required") {
		t.Fatalf("missing command: code=%d error=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"-command", "client", "-scenario", "unported-scenario"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "not been ported") {
		t.Fatalf("unported scenario: code=%d error=%q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"-command", "client", "-requirements", "2099-01-01"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown frozen requirements") {
		t.Fatalf("unknown requirements: code=%d error=%q", code, errOut.String())
	}
}

func TestClientRunnerRejectsUnknownPrefixesAndWrongVersions(t *testing.T) {
	for _, args := range [][]string{
		{"-command", "must-not-run", "-scenario", "auth/iss-invented"},
		{"-command", "must-not-run", "-scenario", "initialize", "-protocol-version", "2026-07-28"},
		{"-command", "must-not-run", "-scenario", "http-standard-headers", "-protocol-version", "2025-11-25"},
		{"-command", "must-not-run", "-scenario", "tools_call", "-protocol-version", "2099-01-01"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || out.Len() != 0 {
			t.Errorf("args=%v code=%d out=%s error=%s", args, code, out.String(), errOut.String())
		}
	}
}
