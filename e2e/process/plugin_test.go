package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tieshou "github.com/pandarick916/unic-plugin-tieshou"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// TestMain lets this test binary re-exec itself as the real external plugin
// subprocess. That exercises the full stdin/stdout binary-frame RPC protocol
// against a real engine.Engine without needing an external unicd daemon.
func TestMain(m *testing.M) {
	if os.Getenv("UNIC_TIESHOU_HELPER") == "1" {
		if err := plugin.Serve(tieshou.New()); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type harness struct {
	eng           *engine.Engine
	stateDir      string
	notifications []string
	mu            sync.Mutex
}

func startHarness(t *testing.T, cfg plugin.Config) *harness {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()

	h := &harness{stateDir: stateDir}
	eng, err := engine.New(ctx, engine.Options{
		DataDir: dir,
		Audit:   &api.AuditOptions{Disabled: true},
		PluginNotify: func(_ api.PluginID, message string) {
			h.mu.Lock()
			h.notifications = append(h.notifications, message)
			h.mu.Unlock()
		},
		Plugins: []api.PluginInstance{
			{
				ID:     api.PluginID(tieshou.ID),
				Config: cfg,
				Process: &api.PluginProcess{
					Path:   exe,
					SHA256: hex.EncodeToString(sum[:]),
					Spec:   tieshou.New().Spec(),
					Args:   []string{"-test.run=^$"},
					Env:    []string{"UNIC_TIESHOU_HELPER=1"},
					Dir:    stateDir,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("engine.New failed: %v", err)
	}
	if err := eng.Start(ctx); err != nil {
		_ = eng.Close(ctx)
		t.Fatalf("engine.Start failed: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		_ = eng.Close(stopCtx)
	})
	h.eng = eng
	return h
}

func startFakeGateway(t *testing.T) string {
	t.Helper()
	const token = "ts_dev_e2e_token"
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/bootstrap", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"device_token":"` + token + `"}`))
	})
	mux.HandleFunc("/v1/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Action string `json:"action"`
			Text   string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"text": "GATEWAY:" + req.Action + ":" + req.Text,
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func commitText(t *testing.T, ctx context.Context, eng *engine.Engine, reqID api.RequestID, text string) api.HistoryID {
	t.Helper()
	handle, err := eng.ImportContent(ctx, api.ContentInput{
		Representations: []api.RepresentationInput{{
			MIME:   "text/plain",
			Size:   int64(len(text)),
			Reader: strings.NewReader(text),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, handle.LeaseID) }()

	res, err := eng.CommitContent(ctx, api.CommitRequest{
		RequestID: reqID,
		LeaseID:   handle.LeaseID,
	})
	if err != nil {
		t.Fatalf("CommitContent: %v", err)
	}
	return res.HistoryID
}

func readHistoryText(t *testing.T, ctx context.Context, eng *engine.Engine, id api.HistoryID) string {
	t.Helper()
	handle, err := eng.RetainHistoryContent(ctx, id)
	if err != nil {
		t.Fatalf("RetainHistoryContent: %v", err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, handle.LeaseID) }()

	r, err := eng.ReadContent(ctx, handle.LeaseID, handle.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("ReadContent: %v", err)
	}
	defer func() { _ = r.Close() }()

	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(data)
}

func TestPluginListsFiveActionsAndRunsThroughGateway(t *testing.T) {
	h := startHarness(t, plugin.Config{"gateway_url": startFakeGateway(t)})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	actions, err := h.eng.ListActions(ctx)
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	if len(actions) != 5 {
		t.Fatalf("expected 5 actions, got %d (%+v)", len(actions), actions)
	}

	srcID := commitText(t, ctx, h.eng, "req-action-src", "hello world")
	res, err := h.eng.RunAction(ctx, api.RunActionRequest{
		RequestID: "act-translate",
		HistoryID: srcID,
		Key:       tieshou.ID + "/translate",
	})
	if err != nil {
		t.Fatalf("RunAction: %v", err)
	}
	if res.HistoryID == srcID {
		t.Fatalf("expected a new history item")
	}
	if got := readHistoryText(t, ctx, h.eng, res.HistoryID); got != "GATEWAY:translate:hello world" {
		t.Fatalf("action result = %q", got)
	}
	if _, err := os.Stat(filepath.Join(h.stateDir, "tieshou-state.json")); err != nil {
		t.Fatalf("device token state file not written: %v", err)
	}
}

func TestPluginBlocksLikelySecretsBeforeSending(t *testing.T) {
	h := startHarness(t, plugin.Config{"gateway_url": startFakeGateway(t)})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	srcID := commitText(t, ctx, h.eng, "req-secret-src", "sk-1234567890abcdefghijklmnop")
	_, err := h.eng.RunAction(ctx, api.RunActionRequest{
		RequestID: "act-secret",
		HistoryID: srcID,
		Key:       tieshou.ID + "/polish",
	})
	if err == nil {
		t.Fatalf("expected action to fail for secret-like text")
	}
}

func TestPluginNotifiesHostOnGatewayFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/bootstrap":
			_, _ = w.Write([]byte(`{"device_token":"ts_dev_e2e_error"}`))
		case "/v1/action":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	h := startHarness(t, plugin.Config{"gateway_url": server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	srcID := commitText(t, ctx, h.eng, "req-error-src", "hello world")
	if _, err := h.eng.RunAction(ctx, api.RunActionRequest{
		RequestID: "act-error",
		HistoryID: srcID,
		Key:       tieshou.ID + "/polish",
	}); err == nil {
		t.Fatalf("expected action to fail while the gateway is unavailable")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		found := slices.Contains(h.notifications, "AI 服务暂时不可用，请稍后再试。")
		h.mu.Unlock()
		if found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("host notification was not forwarded: %v", h.notifications)
}

func TestCueActionsMatchExpectedSignals(t *testing.T) {
	h := startHarness(t, plugin.Config{"gateway_url": startFakeGateway(t)})

	match := func(text string) []api.CueAction {
		t.Helper()
		return h.eng.MatchCueActions(api.CueMatchInput{
			OriginKind: "local_system",
			ItemType:   "text",
			Text:       text,
			SizeBytes:  int64(len(text)),
		})
	}

	keys := func(actions []api.CueAction) []string {
		out := make([]string, 0, len(actions))
		for _, a := range actions {
			out = append(out, a.Key)
		}
		return out
	}

	english := match("This is a normal English sentence with several words.")
	if !slices.Contains(keys(english), tieshou.ID+"/translate") {
		t.Fatalf("translate cue missing for English text: %v", keys(english))
	}

	long := strings.Repeat("这是需要总结的长文本。", 80)
	summarize := match(long)
	if !slices.Contains(keys(summarize), tieshou.ID+"/summarize") {
		t.Fatalf("summarize cue missing for long text: %v", keys(summarize))
	}

	question := match("Could you please check this order for me?")
	replyKeys := keys(question)
	if !slices.Contains(replyKeys, tieshou.ID+"/reply") {
		t.Fatalf("reply cue missing for question: %v", replyKeys)
	}
	if len(replyKeys) < 2 || replyKeys[0] != tieshou.ID+"/reply" {
		t.Fatalf("reply cue should sort first: %v", replyKeys)
	}
}
