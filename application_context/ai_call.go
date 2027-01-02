package application_context

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// What every call to a provider has in common, whoever asks: a place among the
// process-wide slots, the time limit, and failures a person can read.

// inProviderSlot runs call with one of the provider slots, which it waits for at most
// wait, and under d's time limit.
func (g *runtimeAIGeneration) inProviderSlot(ctx context.Context, wait time.Duration, d aiDestination, call func(context.Context) error) error {
	timer := time.NewTimer(min(wait, d.Timeout))
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	case <-timer.C:
		return pluginAgentFailure("This server is busy with other questions to an AI. Try again in a moment.")
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	callCtx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	if callCtx.Err() != nil {
		return context.Cause(callCtx)
	}
	return call(callCtx)
}

// failure says what went wrong when err came of a call to d under ctx. pictures and
// documents say what the request carried.
func (d aiDestination) failure(ctx context.Context, err error, pictures, documents bool) error {
	name := d.name()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return pluginAgentFailure(fmt.Sprintf("%s did not answer within %d seconds. Try again, or ask an administrator to allow it more time.", name, int(d.Timeout/time.Second)))
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	var typed *GenerationProviderError
	if !errors.As(err, &typed) {
		return pluginAgentFailure(fmt.Sprintf("%s could not be asked.", name))
	}
	settings := " An administrator can check it in the settings."
	switch typed.Class {
	case GenerationErrorClassHTTP:
		status := typed.Status
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			return pluginAgentFailure(fmt.Sprintf("%s did not accept the key (%d).", name, status) + settings)
		case status == http.StatusPaymentRequired:
			return pluginAgentFailure(fmt.Sprintf("%s says that there is no credit left (402).", name))
		case status == http.StatusNotFound:
			return pluginAgentFailure(fmt.Sprintf("%s does not know this model or address (404).", name) + settings)
		case status == http.StatusRequestEntityTooLarge:
			return pluginAgentFailure(fmt.Sprintf("This is more than %s takes at once (413). Attach less.", d.Label))
		case status == http.StatusTooManyRequests:
			return pluginAgentFailure(fmt.Sprintf("%s takes no more requests at the moment (429). Try again later.", name))
		case (status == 400 || status == 415 || status == 422) && (pictures || documents):
			what := "pictures"
			if documents {
				what = "PDFs"
			}
			return pluginAgentFailure(fmt.Sprintf("%s refused the request (%d). Perhaps this model does not read %s; an administrator can set that in the settings.", name, status, what))
		case status >= 500:
			return pluginAgentFailure(fmt.Sprintf("%s has a problem of its own at the moment (%d). Try again.", name, status))
		}
		return pluginAgentFailure(fmt.Sprintf("%s refused the request (%d).", name, status))
	case GenerationErrorClassTransport:
		return pluginAgentFailure(fmt.Sprintf("%s cannot be reached.", name))
	case GenerationErrorClassRefusal:
		return pluginAgentFailure(fmt.Sprintf("%s declined to answer this.", name))
	case GenerationErrorClassSize:
		return pluginAgentFailure(fmt.Sprintf("The answer of %s was too long to take.", d.Label))
	}
	return pluginAgentFailure(fmt.Sprintf("%s sent an answer that cannot be read.", name))
}

// callDetails is a log entry about one call to d: who, where and how much, and nothing
// of what was in it.
func (d aiDestination) callDetails(req ConversationRequest, resp ConversationResponse, took time.Duration, failure, cause error) map[string]any {
	texts, pictures, documents, bytes := len(req.System), 0, 0, 0
	for _, m := range req.Messages {
		texts += len(m.Text)
		for _, r := range m.Results {
			texts += len(r.Text)
		}
		for _, p := range m.Parts {
			texts += len(p.Text)
			bytes += len(p.Data)
			switch p.Type {
			case ConversationPartImage:
				pictures++
			case ConversationPartDocument:
				documents++
			}
		}
	}
	details := map[string]any{
		"provider": d.Provider, "model": d.Model, "host": d.Host,
		"textBytes": texts, "pictures": pictures, "documents": documents, "fileBytes": bytes,
		"seconds": took.Round(100 * time.Millisecond).Seconds(), "outcome": "answered",
	}
	if resp.Usage.Prompt != nil {
		details["promptTokens"] = *resp.Usage.Prompt
	}
	if resp.Usage.Completion != nil {
		details["answerTokens"] = *resp.Usage.Completion
	}
	if failure == nil {
		return details
	}
	details["outcome"] = failure.Error()
	var typed *GenerationProviderError
	if errors.As(cause, &typed) {
		details["class"], details["status"] = typed.Class, typed.Status
	}
	return details
}
