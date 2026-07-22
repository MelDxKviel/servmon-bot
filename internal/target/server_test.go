package target

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"servmon-bot/internal/system"
)

func TestAgentAuthenticationAndRemotePing(t *testing.T) {
	const token = "0123456789abcdef"
	local := NewLocal("node1", "Node One", system.New(), nil, nil, nil, nil, Capabilities{})
	server := httptest.NewServer(Handler(local, token, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()

	resp, err := http.Get(server.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	rawTokenReq, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/health", nil)
	rawTokenReq.Header.Set("Authorization", token)
	resp, err = http.DefaultClient.Do(rawTokenReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("raw token status = %d", resp.StatusCode)
	}

	remote, err := NewRemote(RemoteConfig{ID: "node1", Name: "temporary", URL: server.URL, Token: token}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if remote.Name() != "Node One" {
		t.Fatalf("name = %q", remote.Name())
	}
}
