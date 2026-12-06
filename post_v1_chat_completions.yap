if !Authorize(this.Context.Request) {
	RecordRejected("openai", "", "invalid api key")
	this.Context.JSON(401, Unauthorized())
	return
}
req := &ChatRequest{}
if err := decodeBody(this.Context.Request, req); err != nil {
	RecordRejected("openai", "", "invalid request body: "+err.Error())
	this.Context.JSON(400, badRequest(err))
	return
}
req.Source = "openai"
req.Headers = extractAuthHeaders(this.Context.Request)
resp, err := HandleChat(req)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, resp)
