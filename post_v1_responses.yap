client, _ := DetectClient(this.Context.Request)
if !Authorize(this.Context.Request) {
	RecordRejected("responses", client, "", "invalid api key")
	this.Context.JSON(401, Unauthorized())
	return
}
HandleResponses(this.Context.ResponseWriter, this.Context.Request)
