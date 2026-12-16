package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestRunBootstrapsPersistsTokenAndCallsAction(t *testing.T) {
	var bootstraps, actions int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/bootstrap":
			atomic.AddInt32(&bootstraps, 1)
			_, _ = w.Write([]byte(`{"device_token":"ts_dev_test_token"}`))
		case "/v1/action":
			atomic.AddInt32(&actions, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer ts_dev_test_token" {
				t.Errorf("authorization = %q", got)
			}
			var req struct {
				Action string `json:"action"`
				Text   string `json:"text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode request: %v", err)
			}
			if req.Action != "translate" || req.Text != "hello" {
				t.Errorf("request = %+v", req)
			}
			_, _ = w.Write([]byte(`{"text":"你好"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	first, err := New(server.URL+"/", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := first.Run(context.Background(), "translate", "hello")
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if got != "你好" {
		t.Fatalf("first result = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, stateFilename)); err != nil {
		t.Fatalf("state file not written: %v", err)
	}

	second, err := New(server.URL, "", dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err = second.Run(context.Background(), "translate", "hello")
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got != "你好" {
		t.Fatalf("second result = %q", got)
	}
	if bootstraps != 1 {
		t.Fatalf("bootstraps = %d, want 1", bootstraps)
	}
	if actions != 2 {
		t.Fatalf("actions = %d, want 2", actions)
	}
}

func TestRunMapsErrorStatuses(t *testing.T) {
	statusByAction := map[string]int{
		"quota":   http.StatusPaymentRequired,
		"toolong": http.StatusRequestEntityTooLarge,
		"rate":    http.StatusTooManyRequests,
		"service": http.StatusServiceUnavailable,
		"other":   http.StatusBadRequest,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/bootstrap" {
			_, _ = w.Write([]byte(`{"device_token":"ts_dev_test_token"}`))
			return
		}
		var req struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(statusByAction[req.Action])
	}))
	defer server.Close()

	client, err := New(server.URL, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]Kind{
		"quota":   KindQuotaExhausted,
		"toolong": KindTextTooLong,
		"rate":    KindRateLimited,
		"service": KindServiceUnavailable,
		"other":   KindOther,
	}
	for action, want := range cases {
		_, err := client.Run(context.Background(), action, "hello")
		if got := KindOf(err); got != want {
			t.Fatalf("action %s: kind = %v, want %v (err %v)", action, got, want, err)
		}
	}
}

func TestRunRebootstrapsAfterUnauthorized(t *testing.T) {
	var bootstraps int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/bootstrap":
			n := atomic.AddInt32(&bootstraps, 1)
			if n == 1 {
				_, _ = w.Write([]byte(`{"device_token":"ts_dev_first"}`))
			} else {
				_, _ = w.Write([]byte(`{"device_token":"ts_dev_second"}`))
			}
		case "/v1/action":
			if r.Header.Get("Authorization") != "Bearer ts_dev_second" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"text":"ok"}`))
		}
	}))
	defer server.Close()

	client, err := New(server.URL, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Run(context.Background(), "polish", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" || bootstraps != 2 {
		t.Fatalf("result=%q bootstraps=%d", got, bootstraps)
	}
}

func TestLicenseIsRedeemedOnce(t *testing.T) {
	var redeems int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/bootstrap":
			_, _ = w.Write([]byte(`{"device_token":"ts_dev_test_token"}`))
		case "/v1/license/redeem":
			atomic.AddInt32(&redeems, 1)
			if r.Header.Get("Authorization") != "Bearer ts_dev_test_token" {
				t.Errorf("unexpected authorization %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"plan":"pro","limit":600,"used":0,"remaining":600}`))
		case "/v1/action":
			_, _ = w.Write([]byte(`{"text":"ok"}`))
		}
	}))
	defer server.Close()

	client, err := New(server.URL, "TS-AAAAA-AAAAA-AAAAA-AAAAA", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := client.Run(context.Background(), "polish", "hello"); err != nil {
			t.Fatal(err)
		}
	}
	if redeems != 1 {
		t.Fatalf("redeems = %d, want 1", redeems)
	}
}

func TestInvalidGatewayURL(t *testing.T) {
	for _, raw := range []string{"", "ftp://example.com", "not-a-url", "http://"} {
		if _, err := New(raw, "", t.TempDir()); err == nil {
			t.Fatalf("New(%q) succeeded, want error", raw)
		}
	}
}
