if !Authorize(this.Context.Request) {
	RecordRejected("anthropic", "", "invalid api key or auth token")
	this.Context.JSON(401, anthropicUnauthorized())
	return
}
req := &AnthropicIncomingRequest{}
if err := decodeBody(this.Context.Request, req); err != nil {
	RecordRejected("anthropic", "", "invalid request body: "+err.Error())
	this.Context.JSON(400, anthropicError(err))
	return
}
chat, err := toChatRequest(req)
if err != nil {
	RecordRejected("anthropic", req.Model, err.Error())
	this.Context.JSON(errStatus(err), anthropicError(err))
	return
}
chat.Source = "anthropic"
chat.Headers = extractAuthHeaders(this.Context.Request)
resp, err := HandleChat(chat)
if err != nil {
	this.Context.JSON(errStatus(err), anthropicError(err))
	return
}
this.Context.JSON(200, toAnthropicResponse(resp))
