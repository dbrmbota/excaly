package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbrmbota/excaly/internal/review"
	"github.com/dbrmbota/excaly/internal/server"
)

func submitReviewRequest(srv *server.Server, body string) *http.Request {
	req := authorizedRequest(srv, http.MethodPost, "/api/review/submit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+srv.Addr())
	return req
}

func waitReviewBearerRequest(srv *server.Server, body string) *http.Request {
	req := bearerRequest(srv, http.MethodPost, "/api/control/review/wait", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestReviewSubmitAndWaitRouteAuthLimitsAndMethods(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	file := openFile(t, validScene)
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv := listen(t, file, newBroker(file), server.WithReviewService(svc))

	// Browser route POST /api/review/submit auth/host/origin.
	assertStatus(t, serve(srv, request(srv, http.MethodPost, "/api/review/submit", strings.NewReader(`{"verdict":"approved"}`))), http.StatusForbidden)
	unauthSubmit := request(srv, http.MethodPost, "/api/review/submit", strings.NewReader(`{"verdict":"approved"}`))
	unauthSubmit.Header.Set("Origin", "http://"+srv.Addr())
	assertStatus(t, serve(srv, unauthSubmit), http.StatusUnauthorized)
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodPost, "/api/review/submit", strings.NewReader(`{"verdict":"approved"}`))), http.StatusForbidden)
	bearerSubmit := bearerRequest(srv, http.MethodPost, "/api/review/submit", strings.NewReader(`{"verdict":"approved"}`))
	bearerSubmit.Header.Set("Origin", "http://"+srv.Addr())
	assertStatus(t, serve(srv, bearerSubmit), http.StatusUnauthorized)
	badHostSubmit := submitReviewRequest(srv, `{"verdict":"approved"}`)
	badHostSubmit.Host = "evil.example:80"
	assertStatus(t, serve(srv, badHostSubmit), http.StatusForbidden)

	// Control route POST /api/control/review/wait auth/origin/host.
	assertStatus(t, serve(srv, authorizedRequest(srv, http.MethodPost, "/api/control/review/wait", strings.NewReader(`{"timeoutMs":10}`))), http.StatusUnauthorized)
	waitWithOrigin := waitReviewBearerRequest(srv, `{"timeoutMs":10}`)
	waitWithOrigin.Header.Set("Origin", "http://"+srv.Addr())
	assertStatus(t, serve(srv, waitWithOrigin), http.StatusForbidden)
	waitBadHost := waitReviewBearerRequest(srv, `{"timeoutMs":10}`)
	waitBadHost.Host = "evil.example:80"
	assertStatus(t, serve(srv, waitBadHost), http.StatusForbidden)

	// Wrong methods -> 405.
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := authorizedRequest(srv, m, "/api/review/submit", nil)
		req.Header.Set("Origin", "http://"+srv.Addr())
		assertStatus(t, serve(srv, req), http.StatusMethodNotAllowed)
		assertStatus(t, serve(srv, bearerRequest(srv, m, "/api/control/review/wait", nil)), http.StatusMethodNotAllowed)
	}

	// Media type & 64 KiB cap.
	plainSubmit := submitReviewRequest(srv, `{"verdict":"approved"}`)
	plainSubmit.Header.Set("Content-Type", "text/plain")
	assertStatus(t, serve(srv, plainSubmit), http.StatusUnsupportedMediaType)
	plainWait := waitReviewBearerRequest(srv, `{"timeoutMs":10}`)
	plainWait.Header.Set("Content-Type", "text/plain")
	assertStatus(t, serve(srv, plainWait), http.StatusUnsupportedMediaType)

	bigSubmit := `{"verdict":"approved","globalNote":"` + strings.Repeat("x", 64<<10) + `"}`
	assertStatus(t, serve(srv, submitReviewRequest(srv, bigSubmit)), http.StatusRequestEntityTooLarge)
	bigWait := `{"timeoutMs":10,"pad":"` + strings.Repeat("x", 64<<10) + `"}`
	assertStatus(t, serve(srv, waitReviewBearerRequest(srv, bigWait)), http.StatusRequestEntityTooLarge)

	// Invalid JSON / payloads -> 400.
	for _, bad := range []string{"{", `{"verdict":"approved"}{}`, `{"verdict":"bogus"}`, `{}`} {
		assertStatus(t, serve(srv, submitReviewRequest(srv, bad)), http.StatusBadRequest)
	}
	for _, bad := range []string{
		"{",
		`{"timeoutMs":10}{}`,
		`{"timeoutMs":0}`,
		`{"timeoutMs":-5}`,
		`{"timeoutMs":86400001}`,
		`{"timeoutMs":9223372036854775}`,
		`{"timeoutMs":1.5}`,
		`{"timeoutMs":"10"}`,
	} {
		assertStatus(t, serve(srv, waitReviewBearerRequest(srv, bad)), http.StatusBadRequest)
	}

	// Nil review service -> 503.
	noSvcSrv, err := server.Listen(file, newBroker(file), server.WithStaticFS(defaultStaticFS()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = noSvcSrv.Close() })
	assertStatus(t, serve(noSvcSrv, submitReviewRequest(noSvcSrv, `{"verdict":"approved"}`)), http.StatusServiceUnavailable)
	assertStatus(t, serve(noSvcSrv, waitReviewBearerRequest(noSvcSrv, `{"timeoutMs":10}`)), http.StatusServiceUnavailable)
}

func TestReviewVerdictsSharedRevisionUnavailableSceneAndNotes(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	sceneWithTarget := `{
		"type":"excalidraw",
		"version":2,
		"elements":[
			{"id":"n1","type":"rectangle","x":10,"y":20,"width":100,"height":50},
			{"id":"t1","type":"text","containerId":"n1","text":"Gateway"}
		]
	}`
	file := openFile(t, sceneWithTarget)
	initialBytes, err := os.ReadFile(file.TargetPath())
	if err != nil {
		t.Fatal(err)
	}
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	note, err := store.Add(t.Context(), review.AddInput{ElementIDs: []string{"t1", "gone"}, Body: "rename label"})
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv := listen(t, file, newBroker(file), server.WithReviewService(svc))
	startServing(srv)
	client := browserClient(t, srv)

	// 1. Submit with zero waiters returns delivered=false and does not replay or clear notes.
	submitNoWaitReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/review/submit", strings.NewReader(`{"verdict":"approved","globalNote":"looks fine"}`))
	if err != nil {
		t.Fatal(err)
	}
	submitNoWaitReq.Header.Set("Content-Type", "application/json")
	submitNoWaitReq.Header.Set("Origin", "http://"+srv.Addr())
	noWaitResp, err := client.Do(submitNoWaitReq)
	if err != nil {
		t.Fatal(err)
	}
	var noWaitBody struct {
		Delivered bool `json:"delivered"`
	}
	if err := json.NewDecoder(noWaitResp.Body).Decode(&noWaitBody); err != nil {
		t.Fatal(err)
	}
	_ = noWaitResp.Body.Close()
	if noWaitResp.StatusCode != http.StatusOK || noWaitBody.Delivered {
		t.Fatalf("no-wait submit = status %d, body %+v; want 200 delivered=false", noWaitResp.StatusCode, noWaitBody)
	}

	// Subsequent waiter must not receive replayed submit; instead it times out (408).
	shortWaitReq := waitReviewBearerRequest(srv, `{"timeoutMs":50}`)
	shortWaitReq.RequestURI = ""
	shortResp, err := (&http.Client{Timeout: clientTimeout}).Do(shortWaitReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = shortResp.Body.Close()
	if shortResp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("short wait after orphan submit = %d, want 408", shortResp.StatusCode)
	}

	// 2. All verdicts deliver to concurrent waiters with identical revision, notes, and targets.
	for _, tc := range []struct {
		verdict    string
		globalNote string
	}{
		{review.VerdictApproved, ""},
		{review.VerdictApprovedWithNotes, "minor tweaks"},
		{review.VerdictChangesRequested, "fix arrow"},
	} {
		const waiters = 2
		results := make([]review.Result, waiters)
		errs := make([]error, waiters)
		var wg sync.WaitGroup
		for i := range waiters {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/control/review/wait", strings.NewReader(`{"timeoutMs":5000}`))
				if err != nil {
					errs[idx] = err
					return
				}
				req.Header.Set("Authorization", "Bearer "+srv.Token())
				req.Header.Set("Content-Type", "application/json")
				resp, err := (&http.Client{Timeout: clientTimeout}).Do(req)
				if err != nil {
					errs[idx] = err
					return
				}
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != http.StatusOK {
					errs[idx] = os.ErrInvalid
					return
				}
				errs[idx] = json.NewDecoder(resp.Body).Decode(&results[idx])
			}(i)
		}
		deadline := time.Now().Add(clientTimeout)
		for svc.WaiterCount() < waiters {
			if time.Now().After(deadline) {
				t.Fatal("waiters did not register")
			}
			time.Sleep(5 * time.Millisecond)
		}

		payload, _ := json.Marshal(review.SubmitInput{Verdict: tc.verdict, GlobalNote: tc.globalNote})
		subReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/review/submit", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		subReq.Header.Set("Content-Type", "application/json")
		subReq.Header.Set("Origin", "http://"+srv.Addr())
		subResp, err := client.Do(subReq)
		if err != nil {
			t.Fatal(err)
		}
		var subBody struct {
			Delivered bool `json:"delivered"`
		}
		if err := json.NewDecoder(subResp.Body).Decode(&subBody); err != nil {
			t.Fatal(err)
		}
		_ = subResp.Body.Close()
		if subResp.StatusCode != http.StatusOK || !subBody.Delivered {
			t.Fatalf("submit(%s) = %d, %+v", tc.verdict, subResp.StatusCode, subBody)
		}
		wg.Wait()
		for i := range waiters {
			if errs[i] != nil {
				t.Fatalf("waiter %d error: %v", i, errs[i])
			}
			if results[i].Verdict != tc.verdict || results[i].GlobalNote != tc.globalNote || results[i].Revision != 1 {
				t.Fatalf("waiter %d result = %+v", i, results[i])
			}
			if len(results[i].Notes) != 1 || results[i].Notes[0].ID != note.ID {
				t.Fatalf("waiter %d notes = %+v", i, results[i].Notes)
			}
			if len(results[i].Elements) != 1 || results[i].Elements[0].ID != "t1" || results[i].Elements[0].ContainerID != "n1" || results[i].Elements[0].Label != "Gateway" {
				t.Fatalf("waiter %d elements = %+v", i, results[i].Elements)
			}
			if !reflect.DeepEqual(results[i].UnresolvedIDs, []string{"gone"}) || results[i].ContextError != "" {
				t.Fatalf("waiter %d unresolved/ctx = %v / %q", i, results[i].UnresolvedIDs, results[i].ContextError)
			}
		}
	}

	// 3. Corrupt notes rejects wait at entry (503), and if broken mid-wait fails submit without consuming waiter.
	waiterDone := make(chan review.Result, 1)
	waiterErr := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/control/review/wait", strings.NewReader(`{}`))
		if err != nil {
			waiterErr <- err
			return
		}
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: clientTimeout}).Do(req)
		if err != nil {
			waiterErr <- err
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var res review.Result
		waiterErr <- json.NewDecoder(resp.Body).Decode(&res)
		waiterDone <- res
	}()
	for svc.WaiterCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}

	goodSidecar, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Wait entry while notes corrupt -> 503.
	badEntryReq := waitReviewBearerRequest(srv, `{"timeoutMs":5000}`)
	badEntryRec := serve(srv, badEntryReq)
	assertStatus(t, badEntryRec, http.StatusServiceUnavailable)
	assertErrorBody(t, badEntryRec, "notes unavailable")

	// Submit while notes corrupt -> 503, no path leaked, pending waiter remains alive.
	badSubRec := serve(srv, submitReviewRequest(srv, `{"verdict":"approved"}`))
	assertStatus(t, badSubRec, http.StatusServiceUnavailable)
	assertErrorBody(t, badSubRec, "notes unavailable")
	if strings.Contains(badSubRec.Body.String(), store.Path()) {
		t.Errorf("submit leaked local path: %s", badSubRec.Body.String())
	}
	if svc.WaiterCount() != 1 {
		t.Fatalf("WaiterCount() = %d, want 1 preserved after failed submit", svc.WaiterCount())
	}

	// Restore notes AND break scene on disk (leaving LastValid non-nil) -> submit still delivers with contextError.
	if err := os.WriteFile(store.Path(), goodSidecar, 0o600); err != nil { //nolint:gosec // test temp file
		t.Fatal(err)
	}
	if err := os.WriteFile(file.TargetPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = file.ReloadFromDisk()
	invSubRec := serve(srv, submitReviewRequest(srv, `{"verdict":"changes_requested"}`))
	assertStatus(t, invSubRec, http.StatusOK)
	var invSubBody struct {
		Delivered bool `json:"delivered"`
	}
	decodeBody(t, invSubRec, &invSubBody)
	if !invSubBody.Delivered {
		t.Fatal("expected delivered=true on restored notes with invalid scene")
	}
	if err := <-waiterErr; err != nil {
		t.Fatalf("waiter decode error: %v", err)
	}
	invRes := <-waiterDone
	if invRes.Revision != 2 || invRes.ContextError == "" || len(invRes.Elements) != 0 || !reflect.DeepEqual(invRes.UnresolvedIDs, []string{"t1", "gone"}) {
		t.Fatalf("invalid scene result = %+v, want rev=2 contextError non-empty empty elements and all targets unresolved", invRes)
	}

	// Restore original scene bytes and verify notes still intact.
	if err := os.WriteFile(file.TargetPath(), initialBytes, 0o600); err != nil { //nolint:gosec // test temp file
		t.Fatal(err)
	}
	if doc, err := store.Read(); err != nil || len(doc.Notes) != 1 {
		t.Fatalf("notes mutated across submits: %+v, %v", doc, err)
	}
}

func TestReviewWaitCancellationAndShutdown(t *testing.T) {
	t.Setenv("EXCALY_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	file := openFile(t, validScene)
	store, err := review.NewStore(file.TargetPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	svc := review.NewService(store)
	srv := listen(t, file, newBroker(file), server.WithReviewService(svc))
	startServing(srv)

	// Client cancellation retires waiter.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancelErr := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(cancelCtx, http.MethodPost, srv.URL()+"api/control/review/wait", strings.NewReader(`{"timeoutMs":5000}`))
		if err != nil {
			cancelErr <- err
			return
		}
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: clientTimeout}).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		cancelErr <- err
	}()
	for svc.WaiterCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-cancelErr; err == nil {
		t.Fatal("expected cancelled wait request error")
	}
	deadline := time.Now().Add(clientTimeout)
	for svc.WaiterCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("WaiterCount = %d after cancel, want 0", svc.WaiterCount())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Server shutdown returns 503 before HTTP drain.
	shutdownStatus := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"api/control/review/wait", strings.NewReader(`{"timeoutMs":5000}`))
		if err != nil {
			shutdownStatus <- -1
			return
		}
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: clientTimeout}).Do(req)
		if err != nil {
			shutdownStatus <- -1
			return
		}
		_ = resp.Body.Close()
		shutdownStatus <- resp.StatusCode
	}()
	for svc.WaiterCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown error: %v", err)
	}
	if code := <-shutdownStatus; code != http.StatusServiceUnavailable {
		t.Fatalf("shutdown wait status = %d, want 503", code)
	}
}
