req := &modelAddRequest{}
if err := decodeBody(this.Context.Request, req); err != nil {
	this.Context.JSON(400, badRequest(err))
	return
}
err := AddModel(*req)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, map[string]string{"ok": "model added"})
