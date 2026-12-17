package foundry

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const groupPrefix = "/subscriptions/" + testUUID + "/resourceGroups/test-group"

func groupAccount(name string) string {
	return groupPrefix + "/providers/Microsoft.CognitiveServices/accounts/" + name
}

func groupEndpoint(name string) string { return "https://" + name + ".openai.azure.com/openai/v1" }

type fakeAccount struct {
	name, kind, location string
	deployments          []armDeployment
}

func accountDeployment(account, name, model string) armDeployment {
	d := deployment(name, model)
	d.ID = groupAccount(account) + "/deployments/" + name
	return d
}

// fakeARM serves a resource group; handlers can override any path.
type fakeARM struct {
	accounts []fakeAccount
	override map[string]func(*http.Request) (*http.Response, error)
	mu       sync.Mutex
	paths    []string
	hosts    map[string]bool
	current  atomic.Int32
	peak     atomic.Int32
	delay    time.Duration
}

func (f *fakeARM) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	if f.hosts == nil {
		f.hosts = map[string]bool{}
	}
	f.hosts[r.URL.Host] = true
	handler := f.override[r.URL.Path]
	f.mu.Unlock()
	if handler != nil {
		return handler(r)
	}
	if now := f.current.Add(1); now > f.peak.Load() {
		f.peak.Store(now)
	}
	defer f.current.Add(-1)
	time.Sleep(f.delay)
	if r.URL.Path == groupPrefix+"/providers/Microsoft.CognitiveServices/accounts" {
		var value []map[string]any
		for _, a := range f.accounts {
			value = append(value, map[string]any{"id": groupAccount(a.name), "kind": a.kind})
		}
		return jsonResponse(map[string]any{"value": value}), nil
	}
	for _, a := range f.accounts {
		switch r.URL.Path {
		case groupAccount(a.name):
			return jsonResponse(map[string]any{"id": groupAccount(a.name), "location": a.location,
				"properties": map[string]any{"endpoint": "https://" + a.name + ".openai.azure.com/"}}), nil
		case groupAccount(a.name) + "/deployments":
			value := a.deployments
			if value == nil {
				value = []armDeployment{}
			}
			return jsonResponse(map[string]any{"value": value}), nil
		}
	}
	return textResponse(http.StatusNotFound, "{}"), nil
}

func (f *fakeARM) requested(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.paths {
		if strings.Contains(p, "/accounts/"+name) {
			return true
		}
	}
	return false
}

// ownerGroup mirrors the owner's resource group.
func ownerGroup() *fakeARM {
	return &fakeARM{accounts: []fakeAccount{
		{name: "ddf6-msfoundry", kind: "AIServices", location: "swedencentral",
			deployments: []armDeployment{accountDeployment("ddf6-msfoundry", "embed", "text-embedding-3-large")}},
		{name: "ddf6-foundry-pl", kind: "AIServices", location: "polandcentral",
			deployments: []armDeployment{
				accountDeployment("ddf6-foundry-pl", "gpt-6.3-astra", "gpt-6.3-astra"),
				accountDeployment("ddf6-foundry-pl", "gpt-6.2-astra", "gpt-6.2-astra"),
			}},
		{name: "ddf6-images-pl", kind: "OpenAI", location: "polandcentral",
			deployments: []armDeployment{accountDeployment("ddf6-images-pl", "img", "gpt-image-2.5-sunburst")}},
		{name: "ddf6-documents", kind: "FormRecognizer", location: "swedencentral"},
		{name: "ddf6-images", kind: "AIServices", location: "swedencentral"},
	}}
}

func groupClient(t *testing.T, arm *fakeARM) (*Client, *[]string) {
	t.Helper()
	c, scopes := mockClient(t, arm.RoundTrip)
	c.resourceID = groupAccount("ddf6-msfoundry")
	c.timeout = 10 * time.Second
	return c, scopes
}

func TestRefreshGroupFindsChatDeploymentInNeighborAccount(t *testing.T) {
	arm := ownerGroup()
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Warnings) != 0 || snapshot.Name() != "ddf6-msfoundry" || snapshot.Location != "swedencentral" ||
		len(snapshot.Deployments) != 0 {
		t.Fatalf("unexpected anchor: %+v", snapshot)
	}
	var names []string
	for _, a := range snapshot.Accounts {
		names = append(names, a.Name())
	}
	if strings.Join(names, ",") != "ddf6-foundry-pl,ddf6-images,ddf6-images-pl" {
		t.Fatalf("unexpected accounts: %v", names)
	}
	if arm.requested("ddf6-documents") {
		t.Fatal("a Document Intelligence account was read")
	}
	account, d, err := snapshot.Lookup("ddf6-foundry-pl", "gpt-6.3-astra")
	if err != nil || account.Endpoint != groupEndpoint("ddf6-foundry-pl") || account.Location != "polandcentral" || !d.Reasoning {
		t.Fatalf("lookup failed: %v %+v", err, account)
	}
	if got := len(snapshot.All()); got != 4 {
		t.Fatalf("All() = %d accounts", got)
	}

	// Every discovered account is a verified signing target; nothing else is.
	for _, endpoint := range []string{groupEndpoint("ddf6-msfoundry"), groupEndpoint("ddf6-foundry-pl"), groupEndpoint("ddf6-images-pl")} {
		if err := c.Authorize(request(t, endpoint)); err != nil {
			t.Fatalf("%s: %v", endpoint, err)
		}
	}
	for _, endpoint := range []string{groupEndpoint("ddf6-documents"), groupEndpoint("unknown"), "https://ddf6-foundry-pl.openai.azure.com/openai"} {
		req := request(t, endpoint)
		if err := c.Authorize(req); err == nil || req.Header.Get("Authorization") != "" {
			t.Fatalf("unverified target %s was signed", endpoint)
		}
	}
}

func TestRefreshGroupSameDeploymentNameInTwoAccounts(t *testing.T) {
	arm := ownerGroup()
	arm.accounts[0].deployments = append(arm.accounts[0].deployments, accountDeployment("ddf6-msfoundry", "shared", "gpt-5"))
	arm.accounts[1].deployments = append(arm.accounts[1].deployments, accountDeployment("ddf6-foundry-pl", "shared", "gpt-6.3-astra"))
	arm.accounts[2].deployments = append(arm.accounts[2].deployments, accountDeployment("ddf6-images-pl", "twin", "gpt-5"))
	arm.accounts[1].deployments = append(arm.accounts[1].deployments, accountDeployment("ddf6-foundry-pl", "twin", "gpt-5"))
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a, d, err := snapshot.Lookup("ddf6-foundry-pl", "shared"); err != nil || a.Name() != "ddf6-foundry-pl" || d.ModelName != "gpt-6.3-astra" {
		t.Fatalf("explicit account lookup: %v", err)
	}
	// Legacy selections without an account prefer the anchor account.
	if a, _, err := snapshot.Lookup("", "shared"); err != nil || a.Name() != "ddf6-msfoundry" {
		t.Fatalf("legacy lookup did not prefer the anchor: %v", err)
	}
	// Otherwise the name must be unique across the group.
	if _, _, err := snapshot.Lookup("", "twin"); !errors.Is(err, ErrDeploymentAmbiguous) {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	if a, _, err := snapshot.Lookup("", "gpt-6.2-astra"); err != nil || a.Name() != "ddf6-foundry-pl" {
		t.Fatalf("unique legacy name was not found: %v", err)
	}
	if _, _, err := snapshot.Lookup("ddf6-images-pl", "gpt-6.2-astra"); !errors.Is(err, ErrDeploymentNotFound) {
		t.Fatalf("name resolved in the wrong account: %v", err)
	}
}

func TestRefreshGroupListingDeniedKeepsAnchor(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusUnauthorized} {
		arm := ownerGroup()
		arm.override = map[string]func(*http.Request) (*http.Response, error){
			groupPrefix + "/providers/Microsoft.CognitiveServices/accounts": func(*http.Request) (*http.Response, error) {
				return textResponse(status, "forbidden"), nil
			},
		}
		c, _ := groupClient(t, arm)
		snapshot, err := c.RefreshGroup(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Accounts) != 0 || len(snapshot.Warnings) != 1 || !strings.Contains(snapshot.Warnings[0].Message, "Reader") ||
			!strings.Contains(snapshot.Warnings[0].Cause, "HTTP") {
			t.Fatalf("unexpected result: %+v", snapshot)
		}
		if err := c.Authorize(request(t, groupEndpoint("ddf6-msfoundry"))); err != nil {
			t.Fatal("anchor is no longer usable:", err)
		}
	}
}

func TestRefreshGroupListingDeniedLaterKeepsLastGoodAccounts(t *testing.T) {
	arm := ownerGroup()
	c, _ := groupClient(t, arm)
	if _, err := c.RefreshGroup(context.Background()); err != nil {
		t.Fatal(err)
	}
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupPrefix + "/providers/Microsoft.CognitiveServices/accounts": func(*http.Request) (*http.Response, error) {
			return textResponse(http.StatusForbidden, ""), nil
		},
	}
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := snapshot.Lookup("ddf6-foundry-pl", "gpt-6.3-astra"); err != nil || len(snapshot.Warnings) != 1 {
		t.Fatalf("last good data lost: %v %+v", err, snapshot.Warnings)
	}
	if err := c.Authorize(request(t, groupEndpoint("ddf6-foundry-pl"))); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshGroupOneAccountFails(t *testing.T) {
	arm := ownerGroup()
	failing := true
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupAccount("ddf6-images-pl"): func(r *http.Request) (*http.Response, error) {
			if failing {
				return textResponse(http.StatusInternalServerError, "boom secret-detail"), nil
			}
			return jsonResponse(map[string]any{"id": groupAccount("ddf6-images-pl"), "location": "polandcentral",
				"properties": map[string]any{"endpoint": "https://ddf6-images-pl.openai.azure.com/"}}), nil
		},
	}
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Warnings) != 1 || snapshot.Warnings[0].Account != "ddf6-images-pl" ||
		strings.Contains(snapshot.Warnings[0].Cause, "secret-detail") {
		t.Fatalf("unexpected warnings: %+v", snapshot.Warnings)
	}
	if _, _, err := snapshot.Lookup("ddf6-foundry-pl", "gpt-6.3-astra"); err != nil {
		t.Fatal("healthy neighbor lost:", err)
	}
	if err := c.Authorize(request(t, groupEndpoint("ddf6-images-pl"))); err == nil {
		t.Fatal("a failed account without earlier data became a signing target")
	}

	// After a good refresh, a later failure keeps the account's last data.
	failing = false
	arm.accounts[2].deployments = nil
	if snapshot, err = c.RefreshGroup(context.Background()); err != nil || len(snapshot.Warnings) != 0 {
		t.Fatalf("recovery failed: %v %+v", err, snapshot.Warnings)
	}
	arm.accounts[2].deployments = []armDeployment{accountDeployment("ddf6-images-pl", "chat2", "gpt-5")}
	failing = true
	if snapshot, err = c.RefreshGroup(context.Background()); err != nil || len(snapshot.Warnings) != 1 {
		t.Fatalf("second failure: %v %+v", err, snapshot.Warnings)
	}
	if err := c.Authorize(request(t, groupEndpoint("ddf6-images-pl"))); err != nil {
		t.Fatal("last good account endpoint was dropped:", err)
	}
}

func TestRefreshGroupAnchorFailureUsesLastGoodData(t *testing.T) {
	arm := ownerGroup()
	c, _ := groupClient(t, arm)
	if _, err := c.RefreshGroup(context.Background()); err != nil {
		t.Fatal(err)
	}
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupAccount("ddf6-msfoundry"): func(*http.Request) (*http.Response, error) {
			return textResponse(http.StatusForbidden, ""), nil
		},
	}
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil || len(snapshot.Warnings) != 1 || snapshot.Warnings[0].Account != "ddf6-msfoundry" || snapshot.Endpoint == "" {
		t.Fatalf("anchor fallback failed: %v %+v", err, snapshot.Warnings)
	}
	if _, _, err := snapshot.Lookup("ddf6-foundry-pl", "gpt-6.3-astra"); err != nil {
		t.Fatal(err)
	}

	// Without earlier data an anchor failure is fatal.
	fresh, _ := groupClient(t, arm)
	if _, err := fresh.RefreshGroup(context.Background()); err == nil {
		t.Fatal("anchor failure without cache succeeded")
	}
}

func TestRefreshGroupPaginationStaysOnGroupPath(t *testing.T) {
	for name, link := range map[string]string{
		"other host":     "https://evil.example/subscriptions/x?$skiptoken=1",
		"other group":    "https://management.azure.com/subscriptions/" + testUUID + "/resourceGroups/other/providers/Microsoft.CognitiveServices/accounts?$skiptoken=1",
		"deployments":    "https://management.azure.com" + groupAccount("ddf6-msfoundry") + "/deployments?$skiptoken=1",
		"other version":  "?api-version=2000-01-01&$skiptoken=1",
		"dot segment":    "https://management.azure.com" + groupPrefix + "/providers/Microsoft.CognitiveServices/../accounts?$skiptoken=1",
		"repeated page":  "?api-version=" + apiVersion,
		"cross resource": "https://management.azure.com" + groupAccount("ddf6-foundry-pl") + "?$skiptoken=1",
	} {
		t.Run(name, func(t *testing.T) {
			arm := ownerGroup()
			arm.override = map[string]func(*http.Request) (*http.Response, error){
				groupPrefix + "/providers/Microsoft.CognitiveServices/accounts": func(r *http.Request) (*http.Response, error) {
					return jsonResponse(map[string]any{"value": []map[string]any{}, "nextLink": link}), nil
				},
			}
			c, _ := groupClient(t, arm)
			snapshot, err := c.RefreshGroup(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Accounts) != 0 || len(snapshot.Warnings) != 1 {
				t.Fatalf("unsafe continuation was followed: %+v", snapshot)
			}
			for host := range arm.hosts {
				if host != "management.azure.com" {
					t.Fatalf("bearer token request reached %s", host)
				}
			}
		})
	}
}

func TestRefreshGroupFollowsSamePathPagination(t *testing.T) {
	arm := ownerGroup()
	listPath := groupPrefix + "/providers/Microsoft.CognitiveServices/accounts"
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		listPath: func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("$skiptoken") == "" {
				return jsonResponse(map[string]any{
					"value":    []map[string]any{{"id": groupAccount("ddf6-msfoundry"), "kind": "AIServices"}},
					"nextLink": "https://management.azure.com" + listPath + "?api-version=" + apiVersion + "&$skiptoken=2"}), nil
			}
			return jsonResponse(map[string]any{"value": []map[string]any{{"id": groupAccount("ddf6-foundry-pl"), "kind": "AIServices"}}}), nil
		},
	}
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil || len(snapshot.Accounts) != 1 || len(snapshot.Warnings) != 0 {
		t.Fatalf("pagination failed: %v %+v", err, snapshot)
	}
}

func TestRefreshGroupRejectsForeignListEntries(t *testing.T) {
	arm := ownerGroup()
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupPrefix + "/providers/Microsoft.CognitiveServices/accounts": func(*http.Request) (*http.Response, error) {
			other := "/subscriptions/" + testUUID + "/resourceGroups/other/providers/Microsoft.CognitiveServices/accounts/foreign"
			return jsonResponse(map[string]any{"value": []map[string]any{{"id": other, "kind": "AIServices"}}}), nil
		},
	}
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil || len(snapshot.Accounts) != 0 || len(snapshot.Warnings) != 1 || arm.requested("foreign") {
		t.Fatalf("foreign account accepted: %v %+v", err, snapshot)
	}
}

func TestRefreshGroupBoundsConcurrency(t *testing.T) {
	arm := ownerGroup()
	arm.accounts = arm.accounts[:1]
	for i := 0; i < 12; i++ {
		name := "extra-" + string(rune('a'+i))
		arm.accounts = append(arm.accounts, fakeAccount{name: name, kind: "OpenAI", location: "swedencentral",
			deployments: []armDeployment{accountDeployment(name, "chat", "gpt-5")}})
	}
	arm.delay = 20 * time.Millisecond
	c, _ := groupClient(t, arm)
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil || len(snapshot.Accounts) != 12 {
		t.Fatalf("refresh failed: %v %d", err, len(snapshot.Accounts))
	}
	if peak := arm.peak.Load(); peak > maxConcurrentAccounts || peak < 2 {
		t.Fatalf("peak concurrency = %d", peak)
	}
}

func TestARMReadsRetryTransientFailures(t *testing.T) {
	arm := ownerGroup()
	var calls atomic.Int32
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupAccount("ddf6-foundry-pl") + "/deployments": func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) < 3 {
				return textResponse(http.StatusServiceUnavailable, ""), nil
			}
			return jsonResponse(map[string]any{"value": arm.accounts[1].deployments}), nil
		},
	}
	c, _ := groupClient(t, arm)
	c.retries, c.retryDelay = 2, time.Millisecond
	snapshot, err := c.RefreshGroup(context.Background())
	if err != nil || len(snapshot.Warnings) != 0 || calls.Load() != 3 {
		t.Fatalf("transient failures were not retried: %v calls=%d %+v", err, calls.Load(), snapshot.Warnings)
	}

	var denied atomic.Int32
	arm.override[groupAccount("ddf6-foundry-pl")+"/deployments"] = func(*http.Request) (*http.Response, error) {
		denied.Add(1)
		return textResponse(http.StatusForbidden, ""), nil
	}
	if _, err := c.RefreshGroup(context.Background()); err != nil || denied.Load() != 1 {
		t.Fatalf("permanent failure was retried: %v calls=%d", err, denied.Load())
	}

	var network atomic.Int32
	arm.override[groupAccount("ddf6-foundry-pl")+"/deployments"] = func(*http.Request) (*http.Response, error) {
		if network.Add(1) == 1 {
			return nil, errors.New("connection reset")
		}
		return jsonResponse(map[string]any{"value": arm.accounts[1].deployments}), nil
	}
	if snapshot, err := c.RefreshGroup(context.Background()); err != nil || len(snapshot.Warnings) != 0 || network.Load() != 2 {
		t.Fatalf("network error was not retried: %v %d", err, network.Load())
	}
}

func TestRefreshGroupCancellationAndSupersede(t *testing.T) {
	arm := ownerGroup()
	c, _ := groupClient(t, arm)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.RefreshGroup(ctx); err == nil {
		t.Fatal("canceled refresh succeeded")
	}

	started, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	arm.override = map[string]func(*http.Request) (*http.Response, error){
		groupAccount("ddf6-msfoundry"): func(r *http.Request) (*http.Response, error) {
			if first.CompareAndSwap(false, true) {
				close(started)
				<-release
			}
			return jsonResponse(map[string]any{"id": groupAccount("ddf6-msfoundry"),
				"properties": map[string]any{"endpoint": "https://ddf6-msfoundry.openai.azure.com/"}}), nil
		},
	}
	done := make(chan error, 1)
	go func() { _, err := c.RefreshGroup(context.Background()); done <- err }()
	<-started
	if _, err := c.RefreshGroup(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("superseded refresh was committed")
	}
}
