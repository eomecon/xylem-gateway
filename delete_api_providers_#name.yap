name := this.Context.Param("name")
err := DeleteProvider(name)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, map[string]string{"ok": "provider deleted"})
