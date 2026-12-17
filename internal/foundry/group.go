package foundry

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
)

const (
	maxConcurrentAccounts = 4
	maxGroupAccounts      = 256
)

const (
	msgGroupListFailed = "Die Konten der Ressourcengruppe konnten nicht ermittelt werden; es werden nur das konfigurierte Konto und zuletzt bekannte Daten verwendet. Dafür ist die Rolle „Reader“ auf der Ressourcengruppe erforderlich."
	msgAccountKept     = "Das Konto konnte nicht gelesen werden; zuletzt bekannte Daten werden weiterverwendet."
	msgAccountSkipped  = "Das Konto konnte nicht gelesen werden und wird übersprungen."
)

// RefreshGroup discovers chat deployments in the configured anchor account and
// in every other OpenAI or AI Services account of the same resource group. A
// failing account never aborts the refresh: its last known data is kept (or the
// account is skipped) and a warning is reported. Without a successful anchor
// read and without earlier data the call fails.
func (c *Client) RefreshGroup(ctx context.Context) (Snapshot, error) {
	if c == nil {
		return Snapshot{}, errors.New("Der Azure-Client ist nicht initialisiert.")
	}
	if ctx == nil || c.credential == nil || c.httpClient == nil {
		return Snapshot{}, errors.New("Azure-Ermittlung erfordert einen initialisierten Client und Kontext.")
	}
	c.mu.Lock()
	c.seq++
	seq := c.seq
	previous := c.last
	c.mu.Unlock()
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var warnings []Warning
	root, err := c.refreshAccountBounded(ctx, c.resourceID)
	if err != nil {
		if caller.Err() != nil || !strings.EqualFold(previous.ResourceID, c.resourceID) || previous.Endpoint == "" {
			return Snapshot{}, err
		}
		root = previous
		root.Accounts = nil
		warnings = append(warnings, Warning{Account: AccountName(c.resourceID), Message: msgAccountKept, Cause: err.Error()})
	}

	known := make(map[string]Snapshot)
	for _, account := range previous.Accounts {
		known[strings.ToLower(account.ResourceID)] = account
	}
	var accounts []Snapshot
	ids, listErr := c.groupAccounts(ctx)
	if listErr != nil {
		warnings = append(warnings, Warning{Message: msgGroupListFailed, Cause: listErr.Error()})
		for _, account := range known {
			if sameGroup(c.resourceID, account.ResourceID) {
				accounts = append(accounts, account)
			}
		}
	} else {
		results := make([]struct {
			account Snapshot
			err     error
		}, len(ids))
		jobs := make(chan int)
		var workers sync.WaitGroup
		for range min(maxConcurrentAccounts, len(ids)) {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for index := range jobs {
					results[index].account, results[index].err = c.refreshAccountBounded(ctx, ids[index])
				}
			}()
		}
		for index := range ids {
			jobs <- index
		}
		close(jobs)
		workers.Wait()
		for index, result := range results {
			if result.err == nil {
				accounts = append(accounts, result.account)
				continue
			}
			warning := Warning{Account: AccountName(ids[index]), Message: msgAccountSkipped, Cause: result.err.Error()}
			if cached, ok := known[strings.ToLower(ids[index])]; ok {
				accounts = append(accounts, cached)
				warning.Message = msgAccountKept
			}
			warnings = append(warnings, warning)
		}
	}
	if err := caller.Err(); err != nil {
		return Snapshot{}, safeError(caller, err, "Azure-Ermittlung")
	}
	sort.Slice(accounts, func(i, j int) bool {
		return strings.ToLower(accounts[i].ResourceID) < strings.ToLower(accounts[j].ResourceID)
	})
	root.Accounts, root.Warnings = accounts, warnings

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seq != seq {
		return Snapshot{}, errors.New("Die Azure-Ermittlung wurde durch eine neuere Aktualisierung ersetzt.")
	}
	c.endpoint = root.Endpoint
	c.others = make(map[string]bool, len(accounts))
	for _, account := range accounts {
		c.others[account.Endpoint] = true
	}
	c.last = root
	return root, nil
}

func (c *Client) refreshAccountBounded(ctx context.Context, resourceID string) (Snapshot, error) {
	if c.accountTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.accountTimeout)
		defer cancel()
	}
	return c.refreshAccount(ctx, resourceID)
}

// groupAccounts lists the OpenAI and AI Services accounts of the anchor's
// resource group, excluding the anchor itself. Accounts of other kinds (for
// example Document Intelligence) are ignored.
func (c *Client) groupAccounts(ctx context.Context) ([]string, error) {
	parts := strings.Split(c.resourceID, "/")
	path := strings.Join(parts[:5], "/") + "/providers/Microsoft.CognitiveServices/accounts"
	budget := int64(maxCatalogBytes)
	seenPages, seenIDs := map[string]bool{}, map[string]bool{}
	var ids []string
	for page, next := 0, c.resourceURL(path); next != ""; page++ {
		if page >= maxPages || seenPages[next] {
			return nil, errors.New("Die Azure-Bereitstellungsliste ist zu lang oder enthaelt wiederholte Seiten.")
		}
		seenPages[next] = true
		var response struct {
			Value *[]struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := c.getJSON(ctx, next, &response, &budget); err != nil {
			return nil, err
		}
		if response.Value == nil {
			return nil, errors.New("Die Azure-Antwort enthaelt keine Bereitstellungsliste.")
		}
		if len(seenIDs)+len(*response.Value) > maxGroupAccounts {
			return nil, errors.New("Die Azure-Bereitstellungsliste ueberschreitet die Mengengrenze.")
		}
		for _, account := range *response.Value {
			key := strings.ToLower(account.ID)
			if !sameGroup(c.resourceID, account.ID) || seenIDs[key] {
				return nil, errors.New("Die Azure-Bereitstellung hat eine ungueltige, fremde oder doppelte ID.")
			}
			seenIDs[key] = true
			if (strings.EqualFold(account.Kind, "OpenAI") || strings.EqualFold(account.Kind, "AIServices")) &&
				!strings.EqualFold(account.ID, c.resourceID) {
				ids = append(ids, account.ID)
			}
		}
		if response.NextLink == "" {
			break
		}
		var err error
		if next, err = c.paginationPathURL(next, response.NextLink, path); err != nil {
			return nil, err
		}
	}
	sort.Strings(ids)
	return ids, nil
}
