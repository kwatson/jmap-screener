// SPDX-License-Identifier: Apache-2.0

package monitor

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kwatson/jmap-screener/internal/config"
	"github.com/kwatson/jmap-screener/internal/db"
	"github.com/kwatson/jmap-screener/internal/jmap"
)

type managedHarness struct {
	t                     *testing.T
	mu                    sync.Mutex
	exists                bool // screener script exists
	active                bool // screener script active
	managed               bool // managed script exists
	reject                bool // reject uploads that include managed
	managedContent        string
	lastBlobHasInclude    bool
	failNextIncludeUpload bool
	downloads             int
	uploads               []string
	client                *jmap.Client
	cfg                   *config.Config
	db                    *db.DB
	resolved              *ResolvedMailboxes
	healthy               atomic.Bool
	state                 string
}

func newManagedHarness(t *testing.T, mode string, exts []string) *managedHarness {
	t.Helper()
	includeRejected.Store(false)
	t.Cleanup(func() { includeRejected.Store(false) })
	h := &managedHarness{t: t, state: "s1"}
	h.db = openMonitorTestDB(t)
	resolved, err := resolvePersistentMailboxes(h.db, reviewMailboxes(), "Screener", "Junk")
	if err != nil {
		t.Fatal(err)
	}
	h.resolved = resolved
	h.cfg = &config.Config{Monitor: config.MonitorConfig{ScreenerMailbox: "Screener", JunkMailbox: "Junk", IncludeManaged: mode}}
	server := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(server.Close)
	h.client = jmap.NewClient(server.URL, "token", "acc1")
	h.client.SetSieveExtensions(exts)
	return h
}

func (h *managedHarness) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case strings.HasPrefix(r.URL.Path, "/upload/"):
		body, _ := io.ReadAll(r.Body)
		if h.failNextIncludeUpload && strings.Contains(string(body), `include "managed"`) {
			h.failNextIncludeUpload = false
			http.Error(w, "unavailable", 503)
			return
		}
		h.lastBlobHasInclude = strings.Contains(string(body), `include "managed"`)
		h.uploads = append(h.uploads, string(body))
		_ = json.NewEncoder(w).Encode(map[string]string{"blobId": "blob1"})
		return
	case strings.HasPrefix(r.URL.Path, "/download/"):
		h.downloads++
		_, _ = w.Write([]byte(h.managedContent))
		return
	}
	var req jmap.Request
	_ = json.NewDecoder(r.Body).Decode(&req)
	method := req.MethodCalls[0][0].(string)
	args := req.MethodCalls[0][1].(map[string]interface{})
	switch method {
	case "Mailbox/get":
		writeMonitorJMAP(w, method, map[string]interface{}{"list": reviewMailboxes()})
	case "Email/changes":
		writeMonitorJMAP(w, method, map[string]interface{}{"newState": h.state})
	case "SieveScript/get":
		list := []interface{}{}
		if h.exists {
			list = append(list, map[string]interface{}{"id": "scr", "name": "screener", "isActive": h.active, "blobId": "b0"})
		}
		if h.managed {
			list = append(list, map[string]interface{}{"id": "mgd", "name": "managed", "isActive": false, "blobId": "bm"})
		}
		writeMonitorJMAP(w, method, map[string]interface{}{"list": list})
	case "SieveScript/set":
		res := map[string]interface{}{}
		if h.reject && h.lastBlobHasInclude {
			rejected := map[string]interface{}{}
			for _, k := range []string{"create", "update"} {
				if m, ok := args[k].(map[string]interface{}); ok {
					for id := range m {
						rejected[id] = map[string]string{"type": "invalidSieve", "description": "include not allowed"}
					}
					res["notCreated"], res["notUpdated"] = rejected, rejected
					if k == "create" {
						delete(res, "notUpdated")
					} else {
						delete(res, "notCreated")
					}
				}
			}
			writeMonitorJMAP(w, method, res)
			return
		}
		if create, ok := args["create"].(map[string]interface{}); ok {
			created := map[string]interface{}{}
			for k := range create {
				created[k] = map[string]string{"id": "scr"}
			}
			res["created"] = created
		}
		if update, ok := args["update"].(map[string]interface{}); ok {
			updated := map[string]interface{}{}
			for k := range update {
				updated[k] = nil
			}
			res["updated"] = updated
		}
		h.exists, h.active = true, true
		writeMonitorJMAP(w, method, res)
	default:
		h.t.Errorf("unexpected %s", method)
	}
}

func (h *managedHarness) cycle() {
	h.t.Helper()
	state, err := runMonitorCycle(h.cfg, h.client, h.db, h.resolved, h.state, &h.healthy)
	if err != nil {
		h.t.Fatal(err)
	}
	h.state = state
}

func (h *managedHarness) lastUpload() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.uploads) == 0 {
		return ""
	}
	return h.uploads[len(h.uploads)-1]
}

func (h *managedHarness) uploadCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.uploads)
}

func (h *managedHarness) set(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f()
}

func (h *managedHarness) persisted() bool {
	v, _ := h.db.GetBoolState(sieveIncludesManagedKey)
	return v
}

var includeExts = []string{"fileinto", "include"}

func TestSelfHealReuploadsInactiveScreener(t *testing.T) {
	h := newManagedHarness(t, "auto", includeExts)
	h.exists, h.active = true, false
	h.cycle()
	if h.uploadCount() != 1 || !h.active {
		t.Fatalf("uploads=%d active=%v", h.uploadCount(), h.active)
	}
	h.cycle() // healthy now: no further upload
	if h.uploadCount() != 1 {
		t.Fatalf("unexpected re-upload, uploads=%d", h.uploadCount())
	}
}

func TestSelfHealIncludeFollowsManagedScript(t *testing.T) {
	h := newManagedHarness(t, "auto", includeExts)
	h.exists, h.active = true, true
	h.cycle()
	if h.uploadCount() != 0 {
		t.Fatalf("healthy cycle uploaded")
	}
	h.set(func() { h.managed = true })
	h.cycle()
	if h.uploadCount() != 1 || !strings.Contains(h.lastUpload(), `include "managed";`) || !h.persisted() {
		t.Fatalf("managed appeared: uploads=%d persisted=%v", h.uploadCount(), h.persisted())
	}
	h.cycle()
	if h.uploadCount() != 1 {
		t.Fatalf("stable state re-uploaded")
	}
	h.set(func() { h.managed = false })
	h.cycle()
	if h.uploadCount() != 2 || strings.Contains(h.lastUpload(), "include") || h.persisted() {
		t.Fatalf("managed disappeared: uploads=%d persisted=%v", h.uploadCount(), h.persisted())
	}
}

func TestIncludeManagedOffNeverIncludes(t *testing.T) {
	h := newManagedHarness(t, "off", includeExts)
	h.managed = true
	h.cycle()
	h.cycle()
	if h.uploadCount() != 1 || strings.Contains(h.lastUpload(), "include") || h.persisted() {
		t.Fatalf("uploads=%d script=%s", h.uploadCount(), h.lastUpload())
	}
}

func TestIncludeManagedRequiresServerExtension(t *testing.T) {
	h := newManagedHarness(t, "auto", []string{"fileinto"})
	h.managed = true
	h.cycle()
	h.cycle()
	if h.uploadCount() != 1 || strings.Contains(h.lastUpload(), "include") {
		t.Fatalf("uploads=%d script=%s", h.uploadCount(), h.lastUpload())
	}
}

func TestIncludeRejectedRetriesWithoutAndStops(t *testing.T) {
	h := newManagedHarness(t, "auto", includeExts)
	h.managed, h.reject = true, true
	h.cycle()
	if h.uploadCount() != 2 || strings.Contains(h.lastUpload(), "include") || h.persisted() {
		t.Fatalf("fallback: uploads=%d script=%s", h.uploadCount(), h.lastUpload())
	}
	if !includeRejected.Load() {
		t.Fatal("rejection not remembered")
	}
	h.cycle()
	h.cycle()
	if h.uploadCount() != 2 {
		t.Fatalf("include retried after rejection, uploads=%d", h.uploadCount())
	}
}

func TestIncludeTransientFailureFallsBackThenRetries(t *testing.T) {
	h := newManagedHarness(t, "auto", includeExts)
	h.managed, h.failNextIncludeUpload = true, true
	h.cycle()
	if h.uploadCount() != 1 || strings.Contains(h.lastUpload(), "include") || h.persisted() {
		t.Fatalf("fallback: uploads=%d", h.uploadCount())
	}
	if includeRejected.Load() {
		t.Fatal("transient failure must not mark include rejected")
	}
	h.cycle()
	if h.uploadCount() != 2 || !strings.Contains(h.lastUpload(), `include "managed";`) || !h.persisted() {
		t.Fatalf("retry: uploads=%d persisted=%v", h.uploadCount(), h.persisted())
	}
}

func TestManagedMissingStopWarningDoesNotBlockUpload(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	h := newManagedHarness(t, "auto", includeExts)
	h.managed = true
	h.managedContent = "set \"rule\" \"1 42 0 0 Newsletters\";\nif address :is \"from\" \"a@b.c\" {\n fileinto \"x\";\n}\n"
	h.cycle()
	if h.uploadCount() != 1 || !strings.Contains(h.lastUpload(), `include "managed";`) {
		t.Fatalf("uploads=%d", h.uploadCount())
	}
	if h.downloads == 0 {
		t.Fatal("managed blob was not downloaded")
	}
	if !strings.Contains(buf.String(), "Newsletters") {
		t.Fatalf("warning did not name rule: %s", buf.String())
	}
}
