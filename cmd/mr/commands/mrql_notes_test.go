package commands

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"mahresources/cmd/mr/output"
)

// The server's notes on a result reach stderr for a flat and a grouped result,
// and leave stdout alone.
func TestPrintMRQLResponseWritesNotesToStderr(t *testing.T) {
	run := func(raw string) (stdout, stderr string) {
		oldOut, oldErr := os.Stdout, os.Stderr
		outR, outW, _ := os.Pipe()
		errR, errW, _ := os.Pipe()
		os.Stdout, os.Stderr = outW, errW
		printMRQLResponse(output.Options{}, json.RawMessage(raw))
		outW.Close()
		errW.Close()
		os.Stdout, os.Stderr = oldOut, oldErr
		o, _ := io.ReadAll(outR)
		e, _ := io.ReadAll(errR)
		return string(o), string(e)
	}
	const note = `"warnings":["No tag named \"vacaton\"."]`
	flat := `{"entityType":"note","notes":[{"ID":7,"Name":"Trip"}]`
	grouped := `{"entityType":"note","mode":"aggregated","columns":["count"],"rows":[{"count":1}]`
	for _, body := range []string{flat, grouped} {
		plainOut, plainErr := run(body + "}")
		if plainErr != "" {
			t.Errorf("a result without notes wrote %q to stderr", plainErr)
		}
		out, stderr := run(body + "," + note + "}")
		if stderr != "Note: No tag named \"vacaton\".\n" {
			t.Errorf("stderr = %q", stderr)
		}
		if out != plainOut || !strings.Contains(out, "1") && !strings.Contains(out, "Trip") {
			t.Errorf("stdout = %q, without the note %q", out, plainOut)
		}
	}
}
