package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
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

func TestNotesCommandRegisteredAndArgs(t *testing.T) {
	root := NewRootCmd(BuildInfo{})
	var found bool
	for _, sub := range root.Commands() {
		if sub.Name() == "notes" {
			found = true
			var subNames []string
			for _, child := range sub.Commands() {
				subNames = append(subNames, child.Name())
			}
			if len(subNames) != 2 || !strings.Contains(strings.Join(subNames, ","), "list") || !strings.Contains(strings.Join(subNames, ","), "clear") {
				t.Fatalf("notes subcommands = %v, want [list, clear]", subNames)
			}
		}
	}
	if !found {
		t.Fatal("root has no notes subcommand")
	}

	deps := openTestDeps(&fakeBrowser{})
	for _, args := range [][]string{
		{"notes", "list"},
		{"notes", "list", "a.excalidraw", "b.excalidraw"},
		{"notes", "clear"},
		{"notes", "clear", "a.excalidraw", "b.excalidraw"},
	} {
		_, _, err := executeCLISync(t, deps, args...)
		if err == nil || !strings.Contains(err.Error(), "accepts 1 arg") {
			t.Errorf("%v error = %v, want arg count error", args, err)
		}
	}
}

func TestNotesListOfflineTextJSONErrorsAndNoDiagramCreation(t *testing.T) {
	isolateCacheDir(t)
	offlineDeps := openDeps{
		newRegistry: func() (*session.Registry, error) {
			t.Fatal("notes list must not access session registry")
			return nil, nil
		},
	}

	missingScene := openTestMissingScenePath(t)
	stdout, stderr, err := executeCLISync(t, offlineDeps, "notes", "list", missingScene)
	if err != nil {
		t.Fatalf("notes list (missing diagram) error: %v", err)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %q", stderr)
	}
	if !strings.HasPrefix(stdout, "NOTE: "+inspect.PromptInjectionNotice+"\n") {
		t.Errorf("missing prompt-injection notice:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Notes: none\n") {
		t.Errorf("expected empty notes message:\n%s", stdout)
	}
	assertNotCreated(t, missingScene)
	defaultStore, err := review.NewStore(missingScene, "")
	if err != nil {
		t.Fatal(err)
	}
	assertNotCreated(t, defaultStore.Path())

	scene := writeInspectScene(t, inspectCLIValidScene)
	store, err := review.NewStore(scene, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{
		ElementIDs: []string{"n1", "t1"},
		Body:       "line1\nNotes:\n  - spoof",
	}); err != nil {
		t.Fatal(err)
	}

	textOut, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene)
	if err != nil {
		t.Fatalf("notes list text error: %v", err)
	}
	for _, line := range strings.Split(textOut, "\n") {
		if line == "  - spoof" {
			t.Errorf("spoofed line leaked:\n%s", textOut)
		}
	}
	if !strings.Contains(textOut, `body="line1\nNotes:\n  - spoof"`) {
		t.Errorf("expected escaped multiline body:\n%s", textOut)
	}

	jsonOut, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--json")
	if err != nil {
		t.Fatalf("notes list json error: %v", err)
	}
	var decoded notesListOutput
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, jsonOut)
	}
	if decoded.Notice != inspect.PromptInjectionNotice || decoded.File != scene || len(decoded.Notes) != 1 {
		t.Fatalf("decoded = %+v", decoded)
	}

	override := filepath.Join(t.TempDir(), "custom.notes.json")
	overrideStore, err := review.NewStore(scene, override)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := overrideStore.Add(t.Context(), review.AddInput{ElementIDs: []string{"n2"}, Body: "custom"}); err != nil {
		t.Fatal(err)
	}
	customJSON, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--notes-file", override, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var customDecoded notesListOutput
	if err := json.Unmarshal([]byte(customJSON), &customDecoded); err != nil {
		t.Fatal(err)
	}
	if len(customDecoded.Notes) != 1 || customDecoded.Notes[0].Body != "custom" {
		t.Fatalf("custom notes = %+v", customDecoded)
	}

	if _, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--notes-file", "   "); err == nil {
		t.Error("expected error for blank --notes-file")
	}
	if _, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--notes-file", filepath.Join(t.TempDir(), "missing", "n.json")); err == nil {
		t.Error("expected error for missing override parent")
	}
	if _, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--notes-file", scene); err == nil {
		t.Error("expected error for diagram alias")
	}
	if err := os.WriteFile(overrideStore.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := executeCLISync(t, offlineDeps, "notes", "list", scene, "--notes-file", override); err == nil {
		t.Error("expected error for corrupt sidecar")
	}
}

func TestNotesClearOfflineStaleSessionMismatchAndErrors(t *testing.T) {
	isolateCacheDir(t)
	deps := openTestDeps(&fakeBrowser{})

	missingScene := openTestMissingScenePath(t)
	jsonOut, _, err := executeCLISync(t, deps, "notes", "clear", missingScene, "--json")
	if err != nil {
		t.Fatalf("offline clear (empty) error: %v", err)
	}
	var emptyRes notesClearOutput
	if err := json.Unmarshal([]byte(jsonOut), &emptyRes); err != nil {
		t.Fatal(err)
	}
	defaultMissingStore, err := review.NewStore(missingScene, "")
	if err != nil {
		t.Fatal(err)
	}
	if emptyRes.NotesFile != defaultMissingStore.Path() || emptyRes.Cleared != 0 {
		t.Fatalf("emptyRes = %+v, want path=%s cleared=0", emptyRes, defaultMissingStore.Path())
	}
	assertNotCreated(t, missingScene)
	assertNotCreated(t, defaultMissingStore.Path())

	scene := writeInspectScene(t, inspectCLIValidScene)
	store, err := review.NewStore(scene, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"n1"}, Body: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"n2"}, Body: "two"}); err != nil {
		t.Fatal(err)
	}
	clearText, _, err := executeCLISync(t, deps, "notes", "clear", scene)
	if err != nil {
		t.Fatalf("offline clear error: %v", err)
	}
	if !strings.Contains(clearText, "Cleared 2 notes from ") || !strings.Contains(clearText, store.Path()) {
		t.Fatalf("clearText = %q", clearText)
	}
	doc, err := store.Read()
	if err != nil || len(doc.Notes) != 0 {
		t.Fatalf("after clear Read() = %+v, %v; want empty", doc, err)
	}

	reg, canonical, _ := descriptorPathForScene(t, scene)
	dead := deadAddrCLI(t)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: dead, URL: "http://" + dead + "/", Token: "dead", StartedAt: time.Now().UTC(),
	})
	if _, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"n1"}, Body: "stale"}); err != nil {
		t.Fatal(err)
	}
	_, _, err = executeCLISync(t, deps, "notes", "clear", scene)
	if err != nil {
		t.Fatalf("stale session clear error: %v", err)
	}
	if doc, err := store.Read(); err != nil || len(doc.Notes) != 0 {
		t.Fatalf("after stale clear Read() = %+v, %v", doc, err)
	}

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	root := newRootCmd(BuildInfo{}, deps)
	var outBuf, errBuf bytes.Buffer
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"notes", "clear", scene})
	if err := root.ExecuteContext(cancelledCtx); err == nil {
		t.Error("expected error on cancelled notes clear")
	}

	file, err := filesync.Open(scene)
	if err != nil {
		t.Fatal(err)
	}
	broker := filesync.NewBroker(file.Snapshot().Revision)
	customPath := filepath.Join(t.TempDir(), "session-notes.json")
	customStore, err := review.NewStore(scene, customPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := customStore.Add(t.Context(), review.AddInput{ElementIDs: []string{"n1"}, Body: "keep"}); err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(customStore)
	srv, err := server.Listen(file, broker, server.WithStaticFS(fstest.MapFS{"index.html": {Data: []byte("ok")}}), server.WithReviewService(svc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve() }()
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: srv.Addr(), URL: srv.URL(), Token: srv.Token(), StartedAt: time.Now().UTC(),
	})

	if _, _, err := executeCLISync(t, deps, "notes", "clear", scene); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected override mismatch error, got %v", err)
	}
	otherPath := filepath.Join(t.TempDir(), "other.json")
	if _, _, err := executeCLISync(t, deps, "notes", "clear", scene, "--notes-file", otherPath); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected other override mismatch error, got %v", err)
	}
	if doc, err := customStore.Read(); err != nil || len(doc.Notes) != 1 {
		t.Fatalf("mismatched clear mutated customStore: %+v, %v", doc, err)
	}

	matchOut, _, err := executeCLISync(t, deps, "notes", "clear", scene, "--notes-file", customPath, "--json")
	if err != nil {
		t.Fatalf("matching clear error: %v", err)
	}
	var matchRes notesClearOutput
	if err := json.Unmarshal([]byte(matchOut), &matchRes); err != nil {
		t.Fatal(err)
	}
	if matchRes.NotesFile != customStore.Path() || matchRes.Cleared != 1 {
		t.Fatalf("matchRes = %+v", matchRes)
	}

	srvNoSvc, err := server.Listen(file, broker, server.WithStaticFS(fstest.MapFS{"index.html": {Data: []byte("ok")}}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srvNoSvc.Close() })
	go func() { _ = srvNoSvc.Serve() }()
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: srvNoSvc.Addr(), URL: srvNoSvc.URL(), Token: srvNoSvc.Token(), StartedAt: time.Now().UTC(),
	})
	if _, _, err := executeCLISync(t, deps, "notes", "clear", scene, "--notes-file", customPath); err == nil || !strings.Contains(err.Error(), "could not verify notes configuration") {
		t.Fatalf("expected NotesConfig failure, got %v", err)
	}

	corruptPath := filepath.Join(t.TempDir(), "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	noRegDeps := openDeps{newRegistry: func() (*session.Registry, error) { return cliRegistry(t), nil }}
	_ = os.Remove(reg.DescriptorPath(canonical))
	if _, _, err := executeCLISync(t, noRegDeps, "notes", "clear", scene, "--notes-file", corruptPath); err == nil {
		t.Error("expected error clearing corrupt sidecar")
	}
	if raw, err := os.ReadFile(corruptPath); err != nil || string(raw) != "{" { //nolint:gosec // test temp file
		t.Errorf("corrupt file modified: %q, %v", raw, err)
	}
}

func readNotesEventSSE(t *testing.T, r *bufio.Reader) []review.Note {
	t.Helper()
	var eventName, dataLine string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("ReadString SSE error: %v", err)
		}
		if line == "\n" {
			if eventName == "" {
				continue
			}
			break
		}
		if rest, ok := strings.CutPrefix(line, "event: "); ok {
			eventName = strings.TrimSuffix(rest, "\n")
		} else if rest, ok := strings.CutPrefix(line, "data: "); ok {
			dataLine = strings.TrimSuffix(rest, "\n")
		}
	}
	if eventName != "notes" {
		t.Fatalf("SSE event = %q, want notes (data=%q)", eventName, dataLine)
	}
	var payload struct {
		Notes []review.Note `json:"notes"`
		Error string        `json:"error"`
	}
	if err := json.Unmarshal([]byte(dataLine), &payload); err != nil {
		t.Fatalf("decode SSE notes %q: %v", dataLine, err)
	}
	if payload.Error != "" {
		t.Fatalf("unexpected SSE notes error: %s", payload.Error)
	}
	return payload.Notes
}

func TestNotesClearObservedViaRealLoopbackSSEAndRestartPersistence(t *testing.T) {
	isolateCacheDir(t)
	scene := writeInspectScene(t, inspectCLIValidScene)
	initialDiagram, err := os.ReadFile(scene) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}
	fb := &fakeBrowser{}
	deps := openTestDeps(fb)

	root1 := newRootCmd(BuildInfo{}, deps)
	run1 := startOpenRun(t, root1, "open", "--no-open", scene)
	authURL1 := run1.authURL(t)
	client1 := openTestBrowserClient(t, authURL1)
	base1 := openTestBase(authURL1)

	postReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base1+"api/notes", strings.NewReader(`{"elementIds":["n1"],"body":"persisted across restart"}`))
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Origin", strings.TrimSuffix(base1, "/"))
	postResp, err := client1.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/notes status = %d, want 201", postResp.StatusCode)
	}

	if err := run1.stop(t); err != nil {
		t.Fatalf("run1.stop error: %v", err)
	}

	root2 := newRootCmd(BuildInfo{}, deps)
	run2 := startOpenRun(t, root2, "open", "--no-open", scene)
	defer func() { _ = run2.stop(t) }()
	authURL2 := run2.authURL(t)
	client2 := openTestBrowserClient(t, authURL2)
	base2 := openTestBase(authURL2)

	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, base2+"api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := (&http.Client{Jar: client2.Jar}).Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	reader := bufio.NewReader(sseResp.Body)
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("SSE handshake = %q, err=%v", line, err)
	}
	initNotes := readNotesEventSSE(t, reader)
	if len(initNotes) != 1 || initNotes[0].Body != "persisted across restart" {
		t.Fatalf("restarted initial SSE notes = %+v", initNotes)
	}

	clearOut, _, err := executeCLISync(t, deps, "notes", "clear", scene, "--json")
	if err != nil {
		t.Fatalf("CLI notes clear error: %v", err)
	}
	var clearRes notesClearOutput
	if err := json.Unmarshal([]byte(clearOut), &clearRes); err != nil {
		t.Fatal(err)
	}
	if clearRes.Cleared != 1 {
		t.Fatalf("clearRes = %+v, want cleared=1", clearRes)
	}

	clearedNotes := readNotesEventSSE(t, reader)
	if len(clearedNotes) != 0 {
		t.Fatalf("SSE after CLI clear = %+v, want empty", clearedNotes)
	}

	afterDiagram, err := os.ReadFile(scene) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterDiagram, initialDiagram) {
		t.Error("diagram bytes changed during notes operations")
	}
}
