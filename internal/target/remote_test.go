package target

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRemoteConfigs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	data := `{"hosts":[{"id":"web-1","url":"https://web.test:9080","token":"0123456789abcdef"}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	configs, err := LoadRemoteConfigs(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 1 || configs[0].Name != "web-1" {
		t.Fatalf("configs = %#v", configs)
	}
}

func TestLoadRemoteConfigsRejectsCallbackUnsafeID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	data := `[{"id":"bad:id","url":"https://web.test:9080","token":"0123456789abcdef"}]`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRemoteConfigs(path); err == nil {
		t.Fatal("unsafe ID accepted")
	}
}
