p := &ProviderConfig{}
if err := decodeBody(this.Context.Request, p); err != nil {
	this.Context.JSON(400, badRequest(err))
	return
}
err := AddProvider(*p)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, map[string]string{"ok": "provider created"})
