provider := this.Context.Param("provider")
model := this.Context.Param("name")
err := DeleteModel(provider, model)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, map[string]string{"ok": "model deleted"})
