package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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

func assertSingleStderrExitCode(t *testing.T, stdout, stderr string, err error, wantExit int) {
	t.Helper()
	if stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", stdout)
	}
	if got := ExitCode(err); got != wantExit {
		t.Errorf("ExitCode(%v) = %d, want %d (stderr=%q)", err, got, wantExit, stderr)
	}
	if count := strings.Count(stderr, "Error:"); count != 1 {
		t.Errorf("stderr has %d Error: lines, want 1: %q", count, stderr)
	}
}

func TestReviewWaitCommandRegisteredBoundsAndNoSessionExits(t *testing.T) {
	isolateCacheDir(t)
	root := NewRootCmd(BuildInfo{})
	var found bool
	for _, sub := range root.Commands() {
		if sub.Name() == "review" {
			for _, child := range sub.Commands() {
				if child.Name() == "wait" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("root has no review wait subcommand")
	}

	deps := openTestDeps(&fakeBrowser{})
	for _, args := range [][]string{
		{"review", "wait"},
		{"review", "wait", "a.excalidraw", "b.excalidraw"},
		{"review", "wait", "a.excalidraw", "--bogus"},
		{"review", "wait", "a.excalidraw", "--timeout", "not-a-duration"},
		{"review", "wait", "a.excalidraw", "--timeout", "0s"},
		{"review", "wait", "a.excalidraw", "--timeout", "500us"},
		{"review", "wait", "a.excalidraw", "--timeout", "1500us"},
		{"review", "wait", "a.excalidraw", "--timeout", "-1s"},
		{"review", "wait", "a.excalidraw", "--timeout", "25h"},
	} {
		stdout, stderr, err := executeCLISync(t, deps, args...)
		assertSingleStderrExitCode(t, stdout, stderr, err, 2)
	}

	missingScene := openTestMissingScenePath(t)
	stdout, stderr, err := executeCLISync(t, deps, "review", "wait", missingScene)
	assertSingleStderrExitCode(t, stdout, stderr, err, 2)
	assertNotCreated(t, missingScene)

	scene := writeInspectScene(t, inspectCLIValidScene)
	reg, canonical, _ := descriptorPathForScene(t, scene)
	dead := deadAddrCLI(t)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: dead, URL: "http://" + dead + "/", Token: "dead", StartedAt: time.Now().UTC(),
	})
	stdout, stderr, err = executeCLISync(t, deps, "review", "wait", scene)
	assertSingleStderrExitCode(t, stdout, stderr, err, 2)
}

func TestReviewWaitZeroTabsTimeoutCancelBrokenNotesAndHostileStrings(t *testing.T) {
	isolateCacheDir(t)
	sceneDir := filepath.Join(t.TempDir(), "dir with\nnewline")
	if err := os.MkdirAll(sceneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	scene := filepath.Join(sceneDir, "diagram.excalidraw")
	hostileScene := `{
		"type":"excalidraw",
		"version":2,
		"elements":[
			{"id":"n1","type":"rectangle","x":0,"y":0,"width":80,"height":40},
			{"id":"t1","type":"text","containerId":"n1","text":"Auth\n## FakeHeading\n- fake"}
		]
	}`
	if err := os.WriteFile(scene, []byte(hostileScene), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := filesync.Open(scene)
	if err != nil {
		t.Fatal(err)
	}
	broker := filesync.NewBroker(file.Snapshot().Revision)
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv, err := server.Listen(file, broker, server.WithStaticFS(fstest.MapFS{"index.html": {Data: []byte("ok")}}), server.WithReviewService(svc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	go func() { _ = srv.Serve() }()

	reg, canonical, _ := descriptorPathForScene(t, scene)
	writeDescriptorCLI(t, reg, canonical, session.Descriptor{
		Version: 1, PID: os.Getpid(), FilePath: canonical,
		Addr: srv.Addr(), URL: srv.URL(), Token: srv.Token(), StartedAt: time.Now().UTC(),
	})
	deps := openTestDeps(&fakeBrowser{})

	// 0 tabs: server timeout exits 1.
	stdout, stderr, err := executeCLISync(t, deps, "review", "wait", scene, "--timeout", "60ms")
	assertSingleStderrExitCode(t, stdout, stderr, err, 1)

	// Cancellation exits 2 and retires waiter.
	cancelCtx, cancel := context.WithCancel(t.Context())
	doneCancel := make(chan struct {
		stdout, stderr string
		err            error
	}, 1)
	go func() {
		out, errOut, e := executeCLIWithContext(t, cancelCtx, deps, "review", "wait", scene, "--timeout", "5s")
		doneCancel <- struct {
			stdout, stderr string
			err            error
		}{out, errOut, e}
	}()
	for svc.WaiterCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	canRes := <-doneCancel
	assertSingleStderrExitCode(t, canRes.stdout, canRes.stderr, canRes.err, 2)
	deadline := time.Now().Add(openTestTimeout)
	for svc.WaiterCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("WaiterCount = %d after cancel, want 0", svc.WaiterCount())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Corrupt sidecar -> exit 2.
	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err = executeCLISync(t, deps, "review", "wait", scene, "--timeout", "1s")
	assertSingleStderrExitCode(t, stdout, stderr, err, 2)
	_ = os.Remove(store.Path())

	// Hostile note + hostile globalNote + unresolved target -> Markdown quotes every untrusted string.
	if _, err := store.Add(t.Context(), review.AddInput{
		ElementIDs: []string{"t1", "missing\n## Spoof"},
		Body:       "line1\n## SpoofedSection\n- fake item",
	}); err != nil {
		t.Fatal(err)
	}

	doneHostile := make(chan struct {
		stdout, stderr string
		err            error
	}, 1)
	go func() {
		out, errOut, e := executeCLISync(t, deps, "review", "wait", scene, "--timeout", "5s")
		doneHostile <- struct {
			stdout, stderr string
			err            error
		}{out, errOut, e}
	}()
	for svc.WaiterCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	delivered, err := svc.Submit(review.SubmitInput{
		Verdict:    review.VerdictApprovedWithNotes,
		GlobalNote: "global\n## FakeGlobal\n- spoof",
	}, review.SceneSnapshot{
		Valid:    true,
		Revision: 3,
		Content:  []byte(hostileScene),
	})
	if err != nil || !delivered {
		t.Fatalf("Submit error=%v delivered=%v", err, delivered)
	}
	hRes := <-doneHostile
	if hRes.err != nil || hRes.stderr != "" {
		t.Fatalf("hostile wait err=%v stderr=%q", hRes.err, hRes.stderr)
	}
	if !strings.HasPrefix(hRes.stdout, "NOTE: "+inspect.PromptInjectionNotice+"\n") {
		t.Errorf("missing notice on line 1:\n%s", hRes.stdout)
	}
	for _, line := range strings.Split(hRes.stdout, "\n") {
		if line == "## FakeGlobal" || line == "## SpoofedSection" || line == "## FakeHeading" || line == "## Spoof" || line == "- fake item" || line == "- spoof" || line == "- fake" {
			t.Errorf("spoofed Markdown heading/line leaked: %q\n%s", line, hRes.stdout)
		}
	}
	for _, want := range []string{
		"# Review Verdict: approved_with_notes",
		"- Revision: 3",
		`label="Auth\n## FakeHeading\n- fake"`,
		`body="line1\n## SpoofedSection\n- fake item"`,
		`"global\n## FakeGlobal\n- spoof"`,
		"## Unresolved Targets",
	} {
		if !strings.Contains(hRes.stdout, want) {
			t.Errorf("Markdown output missing %q:\n%s", want, hRes.stdout)
		}
	}
}

func TestReviewWaitFullLifecycleLoopbackAndSSE(t *testing.T) {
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

	postReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base1+"api/notes", strings.NewReader(`{"elementIds":["t1"],"body":"clarify label"}`))
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Origin", strings.TrimSuffix(base1, "/"))
	postResp, err := client1.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	var created review.Note
	if err := json.NewDecoder(postResp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/notes = %d, want 201", postResp.StatusCode)
	}

	waitDone := make(chan struct {
		stdout, stderr string
		err            error
	}, 1)
	go func() {
		out, errOut, e := executeCLISync(t, deps, "review", "wait", scene, "--timeout", "5s", "--json")
		waitDone <- struct {
			stdout, stderr string
			err            error
		}{out, errOut, e}
	}()

	// Retry submit until the waiting CLI command has registered so test needs no blind sleep.
	deadline := time.Now().Add(openTestTimeout)
	for {
		subReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base1+"api/review/submit", strings.NewReader(`{"verdict":"changes_requested","globalNote":"rename login"}`))
		if err != nil {
			t.Fatal(err)
		}
		subReq.Header.Set("Content-Type", "application/json")
		subReq.Header.Set("Origin", strings.TrimSuffix(base1, "/"))
		subResp, err := client1.Do(subReq)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Delivered bool `json:"delivered"`
		}
		if err := json.NewDecoder(subResp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		_ = subResp.Body.Close()
		if subResp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/review/submit = %d, want 200", subResp.StatusCode)
		}
		if body.Delivered {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("review wait CLI never registered before submit")
		}
		time.Sleep(10 * time.Millisecond)
	}

	wRes := <-waitDone
	if wRes.err != nil || wRes.stderr != "" {
		t.Fatalf("review wait error=%v stderr=%q", wRes.err, wRes.stderr)
	}
	var jsonOut reviewWaitJSONOutput
	if err := json.Unmarshal([]byte(wRes.stdout), &jsonOut); err != nil {
		t.Fatalf("decode JSON output %q: %v", wRes.stdout, err)
	}
	if jsonOut.Notice != inspect.PromptInjectionNotice || jsonOut.File != scene ||
		jsonOut.Verdict != review.VerdictChangesRequested || jsonOut.GlobalNote != "rename login" || jsonOut.Revision != 1 {
		t.Fatalf("jsonOut = %+v", jsonOut)
	}
	if len(jsonOut.Notes) != 1 || jsonOut.Notes[0].ID != created.ID {
		t.Fatalf("jsonOut.Notes = %+v", jsonOut.Notes)
	}
	wantElems := []inspect.Target{{ID: "t1", Type: "text", Label: "Login", ContainerID: "n1"}}
	if !reflect.DeepEqual(jsonOut.Elements, wantElems) || len(jsonOut.UnresolvedIDs) != 0 {
		t.Fatalf("elements=%+v unresolved=%v", jsonOut.Elements, jsonOut.UnresolvedIDs)
	}

	if err := run1.stop(t); err != nil {
		t.Fatalf("run1.stop: %v", err)
	}

	// Restart session, confirm note survived submit & restart, then clear and observe via SSE.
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
	if len(initNotes) != 1 || initNotes[0].ID != created.ID {
		t.Fatalf("restarted SSE notes = %+v, want [%s]", initNotes, created.ID)
	}

	clearOut, _, err := executeCLISync(t, deps, "notes", "clear", scene, "--json")
	if err != nil {
		t.Fatalf("notes clear error: %v", err)
	}
	var clearRes notesClearOutput
	if err := json.Unmarshal([]byte(clearOut), &clearRes); err != nil || clearRes.Cleared != 1 {
		t.Fatalf("clearRes = %q, %v", clearOut, err)
	}
	clearedNotes := readNotesEventSSE(t, reader)
	if len(clearedNotes) != 0 {
		t.Fatalf("SSE after clear = %+v, want empty", clearedNotes)
	}

	afterDiagram, err := os.ReadFile(scene) //nolint:gosec // test temp file
	if err != nil || !bytes.Equal(afterDiagram, initialDiagram) {
		t.Fatalf("diagram mutated: err=%v", err)
	}
}
