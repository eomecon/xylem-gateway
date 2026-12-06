if !Authorize(this.Context.Request) {
	RecordRejected("responses", "", "invalid api key")
	this.Context.JSON(401, Unauthorized())
	return
}
HandleResponses(this.Context.ResponseWriter, this.Context.Request)
