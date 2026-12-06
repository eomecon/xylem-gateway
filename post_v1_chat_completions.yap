req := &ChatRequest{}
if err := decodeBody(this.Context.Request, req); err != nil {
	this.Context.JSON(400, badRequest(err))
	return
}
resp, err := HandleChat(req)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, resp)
