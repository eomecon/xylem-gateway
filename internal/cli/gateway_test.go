package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayModelsReadsOpenAIEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.Write([]byte(`{"object":"list","data":[
			{"id":"auto","object":"model","type":"model","owned_by":"xylem-gateway","display_name":"Auto (smart selection)","context_length":200000,"max_context":200000},
			{"id":"xylem-auto-1.1","object":"model","type":"model","owned_by":"xylem-gateway","context_length":200000},
			{"id":"glm-5.3","object":"model","type":"model","owned_by":"ha-gateway","display_name":"GLM 5.3","context_length":1000000,"max_context":1000000,"provider":"ha-gateway","quality":0.9}
		],"has_more":false,"first_id":"auto","last_id":"glm-5.3"}`))
	}))
	defer srv.Close()

	models, err := NewGateway(srv.URL, "").Models()
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("want 1 real model after dropping aliases, got %d: %+v", len(models), models)
	}
	m := models[0]
	if m.Name != "glm-5.3" || m.Display != "GLM 5.3" || m.Provider != "ha-gateway" {
		t.Fatalf("unexpected model: %+v", m)
	}
	if m.MaxContext != 1000000 {
		t.Fatalf("max_context = %d, want context_length fallback 1000000", m.MaxContext)
	}
}

func TestGatewayModelsStillReadsLegacyArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"provider":"p","name":"m","display":"M","max_context":128000}]`))
	}))
	defer srv.Close()

	models, err := NewGateway(srv.URL, "").Models()
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 1 || models[0].Name != "m" || models[0].MaxContext != 128000 {
		t.Fatalf("legacy array not decoded: %+v", models)
	}
}
