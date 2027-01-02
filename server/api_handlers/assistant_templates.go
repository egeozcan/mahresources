package api_handlers

import (
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
)

// AssistantTemplates is the assistant's template workshop (application_context.AssistantTemplates):
// the grounding and the executor that template generation uses, on what the assistant can
// read and nothing else. Queries and plugins do not run in its previews, and it renders
// as a guest, so that no template can show what the reach leaves out.
func AssistantTemplates(reach *application_context.MahresourcesContext, entityType string, carrierID uint, metaSchema string) (application_context.TemplateGenerationInput, application_context.TemplateToolExecutor, error) {
	request := templateGenerateRequest{Target: application_context.TemplateTargetSlot, CategoryID: carrierID, MetaSchema: metaSchema, PrivacyOff: true}
	g, err := groundTemplateInput(reach, nil, entityType, request.Target, request, false, false)
	if err != nil {
		return application_context.TemplateGenerationInput{}, nil, err
	}
	input := g.input
	prepared := harnessPreparation{
		ctx: reach, entityType: entityType, carrier: g.carrier, carrierID: carrierID, carrierName: g.name, sampleRefs: g.sampleRefs,
		request: request, principal: &auth.Principal{Role: models.RoleGuest},
		siblings: g.siblings, metaSchema: g.metaSchema, sectionConfig: g.sectionConfig,
	}
	env := prepared.env(&input)
	return input, env.Executor, nil
}
