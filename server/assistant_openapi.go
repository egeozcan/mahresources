package server

import (
	"net/http"
	"reflect"

	"mahresources/application_context"
	"mahresources/server/openapi"
)

// registerAssistantOpenAPI documents the routes of the chat with the assistant. They
// answer a browser session of an account that may write, and nobody else.
func registerAssistantOpenAPI(r *openapi.Registry) {
	jsonOnly := []openapi.ContentType{openapi.ContentTypeJSON}
	errors := userManagementErrors(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict)
	const chat = assistantPath + "/chats/{id}"
	chatID := openapi.PathParam{Name: "id", Type: "integer", Description: "The chat's id"}
	with := func(params ...openapi.PathParam) []openapi.PathParam { return params }
	register := func(method, path, id, summary, description string, params []openapi.PathParam, request, response reflect.Type) {
		route := openapi.RouteInfo{
			Method: method, Path: path, OperationID: id, Summary: summary, Description: description, Tags: []string{"assistant"},
			PathParams: params, RequestType: request, ResponseType: response, ResponseContentTypes: jsonOnly, ErrorResponses: errors,
		}
		if request != nil {
			route.RequestContentTypes = jsonOnly
		}
		switch id {
		case "getAssistantViewing":
			route.ExtraQueryParams = []openapi.QueryParam{
				{Name: "kind", Type: "string", Required: true, Description: "group, note, resource or tag"},
				{Name: "id", Type: "integer", Required: true, Description: "The item's id"},
				{Name: "chat", Type: "integer", Description: "The chat's id; none for a new chat"},
			}
		case "getAssistantChatUpdates":
			route.ExtraQueryParams = []openapi.QueryParam{{Name: "after", Type: "integer", Description: "The revision the page has"}}
		case "attachAssistantFile":
			route.RequestContentTypes, route.HasFileUpload, route.FileFieldName = []openapi.ContentType{openapi.ContentTypeMultipart}, true, "file"
		case "getAssistantFile":
			route.ResponseContentTypes = []openapi.ContentType{"image/jpeg", "application/pdf", "text/plain"}
		}
		r.Register(route)
	}
	done := reflect.TypeFor[assistantDone]()
	register(http.MethodGet, assistantPath, "getAssistant", "Who the assistant sends to, and the last chat",
		"No destinations: the assistant is switched off.", nil, nil, reflect.TypeFor[assistantStatus]())
	register(http.MethodGet, assistantPath+"/viewing", "getAssistantViewing", "Whether a chat can read an item already",
		"Names a group, note, resource or tag that the person looks at, and says whether the chat can read it.", nil, nil, reflect.TypeFor[assistantViewing]())
	register(http.MethodPost, assistantPath+"/access/preview", "previewAssistantAccess", "What adding items would let the assistant read",
		"Counts the groups, notes and resources behind each item and behind what it links to, and what all of them add to the chat. Nothing is changed.",
		nil, reflect.TypeFor[assistantAccessBody](), reflect.TypeFor[assistantAccessAnswer]())
	register(http.MethodPost, assistantPath+"/messages", "sendAssistantMessage", "Send a message to the assistant",
		"Begins a chat or adds to one, and starts the answer. access lists what the person confirmed that the assistant may read. target must be a destination as getAssistant lists it; a chat that went to another provider before needs newTarget.",
		nil, reflect.TypeFor[assistantMessageBody](), reflect.TypeFor[assistantSent]())
	register(http.MethodPost, assistantPath+"/files", "attachAssistantFile", "Attach a file to a message that is being written",
		"Takes a picture, a PDF or a text, in the form field file. It is dropped after a day if no message takes it.", nil, nil, reflect.TypeFor[application_context.AssistantFileView]())
	fileID := with(openapi.PathParam{Name: "file", Type: "integer", Description: "The file's id"})
	register(http.MethodGet, assistantPath+"/files/{file}", "getAssistantFile", "A file as the assistant gets it", "", fileID, nil, nil)
	register(http.MethodDelete, assistantPath+"/files/{file}", "detachAssistantFile", "Drop a file that was not sent", "", fileID, nil, done)
	register(http.MethodGet, assistantPath+"/chats", "listAssistantChats", "List the person's chats", "The last used comes first.", nil, nil, reflect.TypeFor[[]assistantChatRow]())
	register(http.MethodGet, chat, "getAssistantChat", "A whole chat", "", with(chatID), nil, reflect.TypeFor[application_context.AssistantView]())
	register(http.MethodDelete, chat, "deleteAssistantChat", "Delete a chat with its files", "Ends an answer that is being written.", with(chatID), nil, done)
	register(http.MethodGet, chat+"/updates", "getAssistantChatUpdates", "Wait for news of a chat",
		"Answers when the chat is further than revision after, or after 25 seconds. html is the answer that is being written; when stored changes, read the chat again.",
		with(chatID), nil, reflect.TypeFor[assistantUpdate]())
	register(http.MethodPost, chat+"/stop", "stopAssistantChat", "Stop the answer that is being written", "What was written stays.", with(chatID), nil, done)
	register(http.MethodPost, chat+"/continue", "continueAssistantChat", "Let the assistant go on without a new message", "", with(chatID), nil, done)
	register(http.MethodPost, chat+"/save", "saveAssistantAnswer", "Save an answer as a note",
		"callId saves one table, chart or page of HTML alone; a page becomes a note app. A text with shortcodes or content from other sites is refused with the code confirm until anyway is set.",
		with(chatID), reflect.TypeFor[application_context.AssistantSave](), reflect.TypeFor[application_context.AssistantItem]())
	register(http.MethodPost, chat+"/requests/{request}", "decideAssistantRequest", "Decide about a request of the assistant",
		"action is allow or deny, for questions answer or skip. What is allowed is carried out with the person's own rights. goOn lets the assistant go on at once.",
		with(chatID, openapi.PathParam{Name: "request", Type: "integer", Description: "The request's id"}), reflect.TypeFor[application_context.AssistantDecision](), done)
	register(http.MethodDelete, chat+"/access/{access}", "removeAssistantAccess", "Take an item out of a chat",
		"The assistant reads nothing more of it. What it has read stays in the chat.",
		with(chatID, openapi.PathParam{Name: "access", Type: "integer", Description: "The accessId of the item"}), nil, done)
	register(http.MethodDelete, chat+"/domains/{domain}", "forgetAssistantDomainRule", "Forget what was decided for links to a domain", "",
		with(chatID, openapi.PathParam{Name: "domain", Type: "string", Description: "The domain"}), nil, done)
}
