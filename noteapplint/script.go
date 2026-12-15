package noteapplint

import (
	"fmt"

	"github.com/evanw/esbuild/pkg/api"
)

// syntaxErrors parses one script with esbuild and returns its syntax errors as
// blocking findings. firstLine is the document line of the script's first line.
//
// esbuild's Transform does not know whether code is a classic script or a
// module, so a classic script is parsed wrapped as "(function(){\n...\n})":
// import, export and top-level await are then syntax errors, as they are in a
// browser's classic script, and reported lines shift back by one. A module
// script is parsed as ESM.
func syntaxErrors(src string, module bool, firstLine int) []Finding {
	code, shift := src, 0
	opts := api.TransformOptions{Loader: api.LoaderJS, LogLevel: api.LogLevelSilent, LogLimit: MaxScriptErrors}
	if module {
		opts.Format = api.FormatESModule
	} else {
		code = "(function(){\n" + src + "\n})"
		shift = 1
	}
	res := api.Transform(code, opts)
	var out []Finding
	for _, m := range res.Errors {
		f := Finding{Rule: "script-syntax", Severity: Error, Message: "script syntax error: " + m.Text}
		if m.Location != nil {
			line := m.Location.Line - shift
			if line < 1 {
				line = 1
			}
			f.Line = firstLine + line - 1
			f.Column = m.Location.Column + 1
			f.Message = fmt.Sprintf("script syntax error: %s", m.Text)
		}
		out = append(out, f)
		if len(out) >= MaxScriptErrors {
			break
		}
	}
	return out
}
