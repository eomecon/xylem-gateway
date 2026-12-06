body, err := GetConfig()
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.DATA(200, "application/json", body)
