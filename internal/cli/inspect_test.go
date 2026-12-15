package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dbrmbota/excaly/internal/inspect"
	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/server"
	"github.com/dbrmbota/excaly/internal/session"
	filesync "github.com/dbrmbota/excaly/internal/sync"
)

const inspectCLIValidScene = `{
	"type": "excalidraw",
	"version": 2,
	"elements": [
		{"id": "f1", "type": "frame", "name": "Auth", "x": 0, "y": 0, "width": 400, "height": 300},
		{"id": "n1", "type": "rectangle", "x": 20, "y": 40, "width": 100, "height": 60, "frameId": "f1"},
		{"id": "t1", "type": "text", "containerId": "n1", "text": "Login"},
		{"id": "n2", "type": "rectangle", "x": 600, "y": 40, "width": 100, "height": 60},
		{
			"id": "e1",
			"type": "arrow",
			"x": 120,
			"y": 70,
			"points": [[0, 0], [480, 0]],
			"startBinding": {"elementId": "n1"},
			"endBinding": {"elementId": "n2"}
		}
	]
}`

func writeInspectScene(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "diagram.excalidraw")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInspectCommandRegisteredAndArgs(t *testing.T) {
	root := NewRootCmd(BuildInfo{})
	found := false
	for _, sub := range root.Commands() {
		if sub.Name() == "inspect" {
			found = true
		}
	}
	if !found {
		t.Fatal("root has no inspect subcommand")
	}

	for _, args := range [][]string{{"inspect"}, {"inspect", "a.excalidraw", "b.excalidraw"}} {
		_, _, err := executeCLISync(t, openTestDeps(&fakeBrowser{}), args...)
		if err == nil || !strings.Contains(err.Error(), "accepts 1 arg") {
			t.Errorf("inspect %v error = %v, want arg count error", args, err)
		}
	}
}

func TestInspectOfflineTextJSONFrameAndErrors(t *testing.T) {
	isolateCacheDir(t)
	path := writeInspectScene(t, inspectCLIValidScene)

	offlineDeps := openDeps{
		newRegistry: func() (*session.Registry, error) {
			t.Fatal("offline inspect must not access session registry")
			return nil, nil
		},
	}

	// Text default output.
	stdout, stderr, err := executeCLISync(t, offlineDeps, "inspect", path)
	if err != nil {
		t.Fatalf("inspect text error: %v", err)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %q", stderr)
	}
	if !strings.HasPrefix(stdout, "NOTE: "+inspect.PromptInjectionNotice+"\n") {
		t.Errorf("missing prompt-injection notice on line 1:\n%s", stdout)
	}
	if !strings.Contains(stdout, "label=\"Login\"") || !strings.Contains(stdout, "n2") {
		t.Errorf("unexpected text output:\n%s", stdout)
	}

	// --frame + --json output.
	jsonOut, _, err := executeCLISync(t, offlineDeps, "inspect", path, "--frame", "auth", "--json")
	if err != nil {
		t.Fatalf("inspect --frame --json error: %v", err)
	}
	var summary inspect.Summary
	if err := json.Unmarshal([]byte(jsonOut), &summary); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, jsonOut)
	}
	if summary.Counts != (inspect.Counts{Frames: 1, Nodes: 1, Edges: 1, Freehand: 0}) {
		t.Errorf("frame counts = %+v", summary.Counts)
	}

	// Offline error cases.
	if _, _, err := executeCLISync(t, offlineDeps, "inspect", filepath.Join(t.TempDir(), "missing.excalidraw")); err == nil {
		t.Error("expected error for missing file")
	}
	badPath := writeInspectScene(t, "{bad")
	if _, _, err := executeCLISync(t, offlineDeps, "inspect", badPath); err == nil {
		t.Error("expected error for malformed JSON")
	}
	if _, _, err := executeCLISync(t, offlineDeps, "inspect", path, "--frame", "missing-frame"); err == nil {
		t.Error("expected error for missing frame")
	}
}

func startRealServerForInspect(t *testing.T, scenePath string) (*server.Server, session.Descriptor) {
	t.Helper()
	file, err := filesync.Open(scenePath)
	if err != nil {
		t.Fatalf("filesync.Open(): %v", err)
	}
	broker := filesync.NewBroker(file.Snapshot().Revision)
	staticFS := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	srv, err := server.Listen(file, broker, server.WithStaticFS(staticFS))
	if err != nil {
		t.Fatalf("server.Listen(): %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve() }()

	reg := cliRegistry(t)
	desc := session.Descriptor{
		Version:   1,
		PID:       os.Getpid(),
		FilePath:  file.TargetPath(),
		Addr:      srv.Addr(),
		URL:       srv.URL(),
		Token:     srv.Token(),
		StartedAt: time.Now().UTC(),
	}
	writeDescriptorCLI(t, reg, file.TargetPath(), desc)
	return srv, desc
}

func postBrowserSelection(t *testing.T, client *http.Client, srv *server.Server, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/selection", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/selection error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/selection status = %d, want 204", resp.StatusCode)
	}
}

func TestInspectSelectedLiveSessionCases(t *testing.T) {
	isolateCacheDir(t)
	path := writeInspectScene(t, inspectCLIValidScene)
	deps := openTestDeps(&fakeBrowser{})

	// 1. No session -> actionable error.
	_, _, err := executeCLISync(t, deps, "inspect", path, "--selected")
	if err == nil || !strings.Contains(err.Error(), "no active session") {
		t.Fatalf("expected no active session error, got %v", err)
	}

	// 2. Stale session -> actionable error.
	reg, canonical, _ := descriptorPathForScene(t, path)
	dead := deadAddrCLI(t)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: dead, URL: "http://" + dead + "/", Token: "dead", StartedAt: time.Now().UTC(),
	})
	_, _, err = executeCLISync(t, deps, "inspect", path, "--selected")
	if err == nil || !strings.Contains(err.Error(), "stale session") {
		t.Fatalf("expected stale session error, got %v", err)
	}

	// 3. Active server with 0 SSE tabs -> actionable error.
	srv, _ := startRealServerForInspect(t, path)
	_, _, err = executeCLISync(t, deps, "inspect", path, "--selected")
	if err == nil || !strings.Contains(err.Error(), "no open browser tab") {
		t.Fatalf("expected no open browser tab error, got %v", err)
	}

	// Connect a real browser cookie client + SSE stream so tabs == 1.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: openTestTimeout}
	bootResp, err := client.Get(srv.AuthURL())
	if err != nil {
		t.Fatalf("auth bootstrap error: %v", err)
	}
	_ = bootResp.Body.Close()

	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL()+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := (&http.Client{Jar: jar}).Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events error: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	line, err := bufio.NewReader(sseResp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("unexpected SSE handshake %q, err=%v", line, err)
	}

	// 4. Empty selection with live viewport exits 0.
	postBrowserSelection(t, client, srv, `{"selectedElementIds":[],"viewport":{"x":5,"y":15,"width":1024,"height":768,"zoom":1.25}}`)
	emptyJSON, _, err := executeCLISync(t, deps, "inspect", path, "--selected", "--json")
	if err != nil {
		t.Fatalf("inspect --selected (empty) error: %v", err)
	}
	var emptySummary inspect.Summary
	if err := json.Unmarshal([]byte(emptyJSON), &emptySummary); err != nil {
		t.Fatal(err)
	}
	if emptySummary.Counts != (inspect.Counts{}) || emptySummary.Selection == nil || emptySummary.Selection.Viewport == nil || emptySummary.Selection.Viewport.Zoom != 1.25 {
		t.Fatalf("unexpected empty selection summary: %+v", emptySummary)
	}

	// 5. Populated selection (bound text ID promoted to container n1 -> expands attached edge e1).
	postBrowserSelection(t, client, srv, `{"selectedElementIds":["t1"],"viewport":{"x":0,"y":0,"width":800,"height":600,"zoom":1}}`)
	popText, _, err := executeCLISync(t, deps, "inspect", path, "--selected")
	if err != nil {
		t.Fatalf("inspect --selected (populated text) error: %v", err)
	}
	if !strings.Contains(popText, "Selection: ids=[n1]") || !strings.Contains(popText, "e1 (arrow)") || strings.Contains(popText, "n2 (rectangle)") {
		t.Fatalf("unexpected populated selection text:\n%s", popText)
	}
}

func TestInspectNotesDefaultOverrideAndErrors(t *testing.T) {
	isolateCacheDir(t)
	path := writeInspectScene(t, inspectCLIValidScene)
	offlineDeps := openDeps{
		newRegistry: func() (*session.Registry, error) {
			t.Fatal("inspect without --selected must not access session registry")
			return nil, nil
		},
	}

	defaultStore, err := review.NewStore(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := defaultStore.Add(t.Context(), review.AddInput{ElementIDs: []string{"t1", "missing"}, Body: "default note"}); err != nil {
		t.Fatal(err)
	}

	textOut, stderr, err := executeCLISync(t, offlineDeps, "inspect", path)
	if err != nil {
		t.Fatalf("inspect default notes error: %v", err)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %q", stderr)
	}
	if !strings.Contains(textOut, "Notes:\n") || !strings.Contains(textOut, `body="default note"`) || !strings.Contains(textOut, "unresolved=[missing]") {
		t.Fatalf("unexpected inspect text with notes:\n%s", textOut)
	}

	override := filepath.Join(t.TempDir(), "override.json")
	overrideStore, err := review.NewStore(path, override)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := overrideStore.Add(t.Context(), review.AddInput{ElementIDs: []string{"t1", "n2"}, Body: "auth+n2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := overrideStore.Add(t.Context(), review.AddInput{ElementIDs: []string{"n2"}, Body: "outside auth"}); err != nil {
		t.Fatal(err)
	}
	jsonOut, _, err := executeCLISync(t, offlineDeps, "inspect", path, "--notes-file", override, "--frame", "Auth", "--json")
	if err != nil {
		t.Fatalf("inspect --notes-file --frame --json error: %v", err)
	}
	var summary inspect.Summary
	if err := json.Unmarshal([]byte(jsonOut), &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Notes) != 1 || summary.Notes[0].Body != "auth+n2" || len(summary.Notes[0].ExcludedIDs) != 1 || summary.Notes[0].ExcludedIDs[0] != "n2" {
		t.Fatalf("projected override notes = %+v", summary.Notes)
	}

	if err := os.WriteFile(overrideStore.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptJSON, corruptErr, err := executeCLISync(t, offlineDeps, "inspect", path, "--notes-file", override, "--json")
	if err != nil {
		t.Fatalf("inspect with corrupt notes should still succeed: %v", err)
	}
	if !strings.Contains(corruptErr, "warning: notes unavailable") {
		t.Errorf("expected stderr warning, got %q", corruptErr)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(corruptJSON), &decoded); err != nil {
		t.Fatal(err)
	}
	if _, hasNotes := decoded["notes"]; hasNotes {
		t.Errorf("JSON unexpectedly contains notes alongside notesError: %s", corruptJSON)
	}
	if decoded["notesError"] != "notes unavailable" {
		t.Errorf("notesError = %v", decoded["notesError"])
	}

	if _, _, err := executeCLISync(t, offlineDeps, "inspect", path, "--notes-file", " "); err == nil {
		t.Error("expected error for blank --notes-file")
	}
	missingDiagram := openTestMissingScenePath(t)
	if _, _, err := executeCLISync(t, offlineDeps, "inspect", missingDiagram, "--notes-file", override); err == nil {
		t.Error("expected error for missing diagram")
	}
	assertNotCreated(t, missingDiagram)
}
