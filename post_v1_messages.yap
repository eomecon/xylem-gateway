if !Authorize(this.Context.Request) {
	this.Context.JSON(401, anthropicUnauthorized())
	return
}
req := &AnthropicIncomingRequest{}
if err := decodeBody(this.Context.Request, req); err != nil {
	this.Context.JSON(400, anthropicError(err))
	return
}
chat, err := toChatRequest(req)
if err != nil {
	this.Context.JSON(errStatus(err), anthropicError(err))
	return
}
chat.Headers = extractAuthHeaders(this.Context.Request)
resp, err := HandleChat(chat)
if err != nil {
	this.Context.JSON(errStatus(err), anthropicError(err))
	return
}
this.Context.JSON(200, toAnthropicResponse(resp))
