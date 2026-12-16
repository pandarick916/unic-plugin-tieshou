package tieshou

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/settings"
)

func TestSchemaUpToDate(t *testing.T) {
	generated, err := settings.Generate[Config]()
	if err != nil {
		t.Fatalf("settings.Generate failed: %v", err)
	}
	want := append(generated, '\n')
	if !bytes.Equal(schemaJSON, want) {
		t.Fatalf("settings.schema.json is out of date; run `go generate ./...` and update spec.toml settings_sha256")
	}
}

func TestSpecMatchesManifest(t *testing.T) {
	raw, err := os.ReadFile("spec.toml")
	if err != nil {
		t.Fatalf("read spec.toml: %v", err)
	}
	manifest := string(raw)
	spec := New().Spec()

	checkField := func(key, want string) {
		t.Helper()
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `\s*=\s*"([^"]+)"`)
		m := re.FindStringSubmatch(manifest)
		if len(m) < 2 {
			t.Fatalf("spec.toml missing %q", key)
		}
		if m[1] != want {
			t.Fatalf("spec.toml %s = %q, want %q", key, m[1], want)
		}
	}

	checkField("id", spec.ID)
	checkField("version", spec.Version)
	checkField("settings_sha256", spec.SettingsSHA256)

	sum := sha256.Sum256(schemaJSON)
	if hex.EncodeToString(sum[:]) != spec.SettingsSHA256 {
		t.Fatalf("SettingsSHA256 mismatch")
	}
	for _, action := range spec.Actions {
		if !strings.Contains(manifest, `id = "`+action.ID+`"`) {
			t.Fatalf("spec.toml missing action %q", action.ID)
		}
		if action.Cue != nil && action.Cue.Match != nil && action.Cue.Match.Regex != "" {
			if _, err := regexp.Compile(action.Cue.Match.Regex); err != nil {
				t.Fatalf("action %q cue regex: %v", action.ID, err)
			}
		}
	}
}

func TestInitValidation(t *testing.T) {
	p := New()
	if err := p.Init(context.Background(), nil, nil); err != nil {
		t.Fatalf("Init with nil config failed: %v", err)
	}
	if p.config.GatewayURL != "http://127.0.0.1:8787" {
		t.Fatalf("default gateway URL = %q", p.config.GatewayURL)
	}
	if p.config.License != "" {
		t.Fatalf("default license = %q", p.config.License)
	}

	if err := p.Init(context.Background(), nil, plugin.Config{"unknown_key": true}); !errors.Is(err, plugin.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unknown key, got %v", err)
	}
	if err := p.Init(context.Background(), nil, plugin.Config{"gateway_url": "ftp://example.com"}); !errors.Is(err, plugin.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid gateway URL, got %v", err)
	}

	p = New()
	if err := p.Init(context.Background(), nil, plugin.Config{
		"gateway_url": "https://example.com/api",
		"license":     "TS-AAAAA-AAAAA-AAAAA-AAAAA",
	}); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if p.client == nil {
		t.Fatalf("client was not created")
	}
}
