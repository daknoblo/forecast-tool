package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daknoblo/forecast-tool/internal/foundry"
	"github.com/daknoblo/forecast-tool/internal/models"
	"github.com/daknoblo/forecast-tool/internal/storage"
)

const groupTestPrefix = "/subscriptions/11111111-1111-1111-1111-111111111111/resourceGroups/rg-test/providers/Microsoft.CognitiveServices/accounts/"

func chatDeployment(name, model string) foundry.Deployment {
	return foundry.Deployment{Name: name, ModelName: model, ModelFormat: "OpenAI", ProvisioningState: "Succeeded", Reasoning: true}
}

// groupServer builds a server whose catalog spans an anchor account without
// chat deployments and a neighbor account with chat deployments.
func groupServer(t *testing.T, anchorEndpoint, neighborEndpoint string) (*Server, *storage.Store, *mockFoundry) {
	t.Helper()
	srv, store, mock := foundryTestServer(t)
	mock.snapshot = foundry.Snapshot{
		ResourceID: groupTestPrefix + "ddf6-msfoundry", Location: "swedencentral", Endpoint: anchorEndpoint, RefreshedAt: time.Now(),
		Deployments: []foundry.Deployment{chatDeployment("shared", "gpt-5")},
		Accounts: []foundry.Snapshot{{
			ResourceID: groupTestPrefix + "ddf6-foundry-pl", Location: "polandcentral", Endpoint: neighborEndpoint, RefreshedAt: time.Now(),
			Deployments: []foundry.Deployment{
				chatDeployment("gpt-6.3-astra", "gpt-6.3-astra"), chatDeployment("gpt-6.2-astra", "gpt-6.2-astra"),
				chatDeployment("shared", "gpt-6.3-astra"),
			},
		}},
	}
	return srv, store, mock
}

func TestFoundryChatGoesToTheAccountOfTheDeployment(t *testing.T) {
	var anchorHits, neighborHits atomic.Int32
	respond := func(hits *atomic.Int32) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.Header.Get("Authorization") != "Bearer test-identity-token" {
				t.Error("request was not signed by the identity client")
			}
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"Antwort"}}]}`)
		})
	}
	anchor, neighbor := httptest.NewServer(respond(&anchorHits)), httptest.NewServer(respond(&neighborHits))
	defer anchor.Close()
	defer neighbor.Close()
	srv, store, mock := groupServer(t, anchor.URL+"/openai/v1", neighbor.URL+"/openai/v1")

	for _, tc := range []struct {
		account, deployment string
		wantNeighbor        bool
	}{
		{"ddf6-foundry-pl", "gpt-6.3-astra", true},
		{"ddf6-foundry-pl", "shared", true},
		{"ddf6-msfoundry", "shared", false},
		{"", "shared", false},          // legacy: anchor wins
		{"", "gpt-6.2-astra", true},    // legacy: unique name elsewhere
		{"", "gpt-6.3-astra", true},    // legacy: unique name elsewhere
		{"ddf6-foundry-pl", "", false}, // nothing selected
	} {
		if err := store.Mutate(func(d *models.Data) error {
			d.Settings.AI = models.AISettings{Account: tc.account, Deployment: tc.deployment}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		anchorHits.Store(0)
		neighborHits.Store(0)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/goal/chat", strings.NewReader(`{"prompt":"Hallo"}`)))
		if tc.deployment == "" {
			if rec.Code == 200 || anchorHits.Load()+neighborHits.Load() != 0 {
				t.Fatalf("%+v: call without selection was made", tc)
			}
			continue
		}
		gotNeighbor := neighborHits.Load() == 1 && anchorHits.Load() == 0
		gotAnchor := anchorHits.Load() == 1 && neighborHits.Load() == 0
		if rec.Code != 200 || (tc.wantNeighbor && !gotNeighbor) || (!tc.wantNeighbor && !gotAnchor) {
			t.Fatalf("%+v: wrong destination (anchor=%d neighbor=%d, status %d)", tc, anchorHits.Load(), neighborHits.Load(), rec.Code)
		}
	}
	if mock.auth != 6 {
		t.Fatalf("authorizations = %d", mock.auth)
	}
}

func TestFoundryAmbiguousLegacySelectionAsksForReselection(t *testing.T) {
	srv, _, mock := groupServer(t, "https://a.openai.azure.com/openai/v1", "https://b.openai.azure.com/openai/v1")
	mock.snapshot.Deployments = nil
	mock.snapshot.Accounts = append(mock.snapshot.Accounts, foundry.Snapshot{
		ResourceID: groupTestPrefix + "ddf6-other", Endpoint: "https://c.openai.azure.com/openai/v1",
		Deployments: []foundry.Deployment{chatDeployment("shared", "gpt-5")},
	})
	if _, err := srv.aiConfig(context.Background(), models.AISettings{Deployment: "shared"}); err == nil || !strings.Contains(err.Error(), "mehreren") {
		t.Fatalf("ambiguous legacy name was accepted: %v", err)
	}
	if _, err := srv.aiConfig(context.Background(), models.AISettings{Account: "unknown", Deployment: "gpt-6.3-astra"}); err == nil {
		t.Fatal("deployment of another account was resolved")
	}
	cfg, err := srv.aiConfig(context.Background(), models.AISettings{Account: "ddf6-foundry-pl", Deployment: "gpt-6.3-astra"})
	if err != nil || cfg.Endpoint != "https://b.openai.azure.com/openai/v1" || cfg.Authorize == nil {
		t.Fatalf("explicit selection failed: %v %+v", err, cfg)
	}
}

func TestFoundrySettingsListAccountsAndStoreSelectionWithAccount(t *testing.T) {
	srv, store, mock := groupServer(t, "https://a.openai.azure.com/openai/v1", "https://b.openai.azure.com/openai/v1")
	mock.snapshot.Warnings = []foundry.Warning{{Account: "ddf6-images-pl", Message: "Das Konto konnte nicht gelesen werden und wird übersprungen.", Cause: "Die Azure-Abfrage ist fehlgeschlagen (HTTP 500)."}}
	h := srv.Handler()
	get := func() string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/settings", nil))
		return rec.Body.String()
	}
	body := get()
	for _, want := range []string{
		`<option value="ddf6-foundry-pl/gpt-6.3-astra">gpt-6.3-astra · ddf6-foundry-pl · gpt-6.3-astra</option>`,
		`<option value="ddf6-msfoundry/shared">shared · ddf6-msfoundry · gpt-5</option>`,
		`<option value="ddf6-foundry-pl/shared">shared · ddf6-foundry-pl · gpt-6.3-astra</option>`,
		"Foundry-Konto ddf6-foundry-pl (polandcentral)", "<code>https://b.openai.azure.com/openai/v1</code>",
		"ddf6-images-pl: Das Konto konnte nicht gelesen werden und wird übersprungen. (Die Azure-Abfrage ist fehlgeschlagen (HTTP 500).)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("settings missing %q", want)
		}
	}

	post := func(value string) int {
		t.Helper()
		req := httptest.NewRequest("POST", "/settings", strings.NewReader("section=ai&aiDeployment="+url.QueryEscape(value)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Requested-With", "fetch")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := post("ddf6-foundry-pl/shared"); got != 204 {
		t.Fatalf("save = %d", got)
	}
	if ai := store.Snapshot().Settings.AI; ai.Account != "ddf6-foundry-pl" || ai.Deployment != "shared" {
		t.Fatalf("account was not stored with the deployment: %+v", ai)
	}
	body = get()
	if !strings.Contains(body, `<option value="ddf6-foundry-pl/shared" selected>`) || strings.Contains(body, `<option value="ddf6-msfoundry/shared" selected>`) {
		t.Fatal("the stored account/deployment pair is not the selected option")
	}

	// A plain name resolves like a legacy selection and stores the owning account.
	if got := post("gpt-6.2-astra"); got != 204 || store.Snapshot().Settings.AI.Account != "ddf6-foundry-pl" {
		t.Fatalf("legacy name save = %d %+v", got, store.Snapshot().Settings.AI)
	}
	if got := post("shared"); got != 204 || store.Snapshot().Settings.AI.Account != "ddf6-msfoundry" {
		t.Fatalf("name present in the anchor = %d %+v", got, store.Snapshot().Settings.AI)
	}
	mock.snapshot.Deployments = nil
	mock.snapshot.Accounts = append(mock.snapshot.Accounts, foundry.Snapshot{
		ResourceID: groupTestPrefix + "ddf6-other", Endpoint: "https://c.openai.azure.com/openai/v1",
		Deployments: []foundry.Deployment{chatDeployment("shared", "gpt-5")},
	})
	srv.foundry.lastAttempt = time.Time{}
	if got := post("shared"); got != 400 {
		t.Fatalf("ambiguous name accepted: %d", got)
	}
	for _, bad := range []string{"ddf6-foundry-pl/missing", "other-account/shared", "ddf6-foundry-pl/../shared", "a/b/c"} {
		if got := post(bad); got != 400 {
			t.Fatalf("%q accepted: %d", bad, got)
		}
	}
	if got := post(""); got != 204 || store.Snapshot().Settings.AI.Deployment != "" || store.Snapshot().Settings.AI.Account != "" {
		t.Fatal("clearing the selection kept the account")
	}
}
