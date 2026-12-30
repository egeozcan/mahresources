package application_context

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// PluginAgentView is everything the review window shows about a request, made of the
// same segments as the call itself.
type PluginAgentView struct {
	// State is ready, sending, answered, done_failed or gone.
	State                  string
	Plugin, Label, Purpose string

	Destinations []PluginAgentDestination
	NotOffered   []string
	Earlier      []PluginAgentTurnView
	Message      []PluginAgentSegment
	NotSent      []string
	Instructions []PluginAgentSegment
	Notes        []string
	PlainHTTP    bool

	// Outcome is what became of the last try.
	Outcome   string
	StopOther bool
	// Seconds is how long a call has been running.
	Seconds int
}

// PluginAgentTurnView is one earlier message with its answer.
type PluginAgentTurnView struct {
	Message []PluginAgentSegment
	Answer  string
}

// PluginAgentDestination is one provider the person can choose. Token is good for one
// Send to it.
type PluginAgentDestination struct {
	Provider, Label, Model, Host string
	Token                        string
	// Format is the end of the instructions as this destination gets it, and Tool what
	// is declared beside them.
	Format []PluginAgentSegment
	Tool   *PluginAgentToolView
	Notes  []string
}

// PluginAgentToolView is the tool a model answers with.
type PluginAgentToolView struct {
	Name, Description, Schema string
}

// Review shows a request and, when it is ready to be sent, mints the one-time tokens
// for it. Nothing else hands out a token. It returns nil when there is no such request.
func (s *PluginAgents) Review(owner PluginAgentOwner, plugin, id string, plainHTTP bool) *PluginAgentView {
	all := s.destinations()
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	r := s.store.findLocked(owner, plugin, id)
	if r == nil {
		return nil
	}
	v := &PluginAgentView{
		Plugin: r.pluginName, Label: r.info.Label, Purpose: r.info.Purpose,
		Outcome: r.outcome, StopOther: r.stopOther, PlainHTTP: plainHTTP,
	}
	state, seconds := s.stateLocked(r)
	v.State, v.Seconds = state, seconds
	switch {
	case r.state == pluginAgentFinished:
		return v
	case r.state == pluginAgentAnswered && r.doneFailed:
		v.State = "done_failed"
	}

	v.Instructions = r.instructionSegments()
	v.Message = messageSegments(r.message, r.code)
	v.NotSent = r.notSent
	if c := r.conversation; c != nil {
		for i, turn := range c.turns {
			if r.state == pluginAgentAnswered && i == len(c.turns)-1 {
				break // that one is Message
			}
			v.Earlier = append(v.Earlier, PluginAgentTurnView{Message: messageSegments(turn.message, turn.code), Answer: turn.answer})
		}
	}
	destinations := []pluginAIDestination{}
	switch {
	case r.call != nil:
		destinations = append(destinations, r.call.destination)
	case r.state == pluginAgentReady:
		destinations, v.NotOffered = r.fitting(all)
		// The first is the one that is chosen when the window opens. Whoever sent to their
		// own model and presses Send once more must not send to somebody else.
		isChosen := func(d pluginAIDestination) bool { return d.Provider == r.chosen.Provider }
		if at := slices.IndexFunc(destinations, isChosen); at > 0 {
			chosen := destinations[at]
			destinations = slices.Insert(slices.Delete(destinations, at, at+1), 0, chosen)
		} else if r.chosen.Provider != "" && !slices.ContainsFunc(all, isChosen) {
			v.NotOffered = append(v.NotOffered, r.chosen.Label+", which is no longer set up for plugins")
		}
		r.destinations = destinations
	}
	if len(destinations) > 0 {
		v.Notes = r.notes()
	}
	var tokens map[string]string
	if r.state == pluginAgentReady {
		tokens = r.mintLocked()
	}
	for _, d := range destinations {
		shown := PluginAgentDestination{
			Provider: d.Provider, Label: d.Label, Model: d.Model, Host: d.Host, Token: tokens[d.Provider],
			Format: r.formatSegments(d), Notes: r.destinationNotes(d),
		}
		if r.schema != nil && d.takesTools() {
			shown.Tool = &PluginAgentToolView{Name: pluginAgentAnswerTool, Description: pluginAgentToolText, Schema: indentedJSON(r.schema)}
		}
		v.Destinations = append(v.Destinations, shown)
	}
	return v
}

func (r *pluginAgentRequest) notes() []string {
	var notes []string
	if r.sends(PluginAgentImage) {
		notes = append(notes, "Location and camera details were removed from the pictures.")
	}
	if r.sends(PluginAgentPDF) {
		notes = append(notes, "Documents are sent as they are, with what is written inside them.")
	}
	if r.schema != nil {
		notes = append(notes, fmt.Sprintf("If the answer does not have the expected form, it is asked for once more, with the same content, that answer, and these words: “%s…%s”",
			pluginAgentRepeatHead, pluginAgentRepeatTail))
	}
	return notes
}

func (r *pluginAgentRequest) destinationNotes(d pluginAIDestination) []string {
	var notes []string
	if d.Unencrypted {
		notes = append(notes, "This connection is not encrypted.")
	}
	if d.Provider == "openrouter" {
		notes = append(notes, "OpenRouter hands this on to the company that runs the model.")
	}
	return notes
}

func indentedJSON(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}

// String keeps a view, which holds tokens, out of any log line.
func (v *PluginAgentView) String() string {
	return strings.Join([]string{"agent request", v.Plugin, v.State}, " ")
}
