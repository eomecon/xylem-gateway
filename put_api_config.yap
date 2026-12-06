import "io"

body, err := io.ReadAll(this.Context.Request.Body)
if err != nil {
	this.Context.JSON(400, badRequest(err))
	return
}
err = SaveConfig(body)
if err != nil {
	this.Context.JSON(errStatus(err), ErrorResponse(err))
	return
}
this.Context.JSON(200, map[string]string{"ok": "config saved"})
