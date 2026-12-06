resp, err := ListModels()
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, resp)
