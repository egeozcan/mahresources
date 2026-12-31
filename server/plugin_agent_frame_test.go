package server

import (
	"testing"

	"mahresources/application_context"
)

func TestPluginAgentFrameCountsEveryKindOfFile(t *testing.T) {
	message := []application_context.PluginAgentSegment{{Text: "Read"}, {File: &application_context.PluginAgentFile{}}, {Text: "notes", IsTextFile: true}}
	for n, want := range map[int]string{1: "4 characters", 2: "1 file, 4 characters", 3: "2 files, 9 characters"} {
		if got := countAll(message[:n]); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
