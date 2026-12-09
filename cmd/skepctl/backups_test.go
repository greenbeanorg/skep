package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// D21: restore needs --node and a backup ID; the commands are dispatched.
func TestBackupCommandsParse(t *testing.T) {
	var out, errOut bytes.Buffer
	e := env{stdout: &out, stderr: &errOut}
	for args, want := range map[string]string{
		"backup":          "missing backup command",
		"backup sideways": `unknown backup command "sideways"`,
		"backup restore 0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22": "--node is required",
		"backup restore x --node star":                        "is not a backup ID",
		"vm backup":                                           "missing vm backup command",
		"jail backup destroy j1":                              `unknown jail backup command "destroy"`,
	} {
		err := run(context.Background(), strings.Fields(args), e)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
	out.Reset()
	if err := run(context.Background(), []string{"backup", "help"}, e); err != nil || !strings.Contains(out.String(), "--over is\nrefused") {
		t.Errorf("help: %v %q", err, out.String())
	}
}
