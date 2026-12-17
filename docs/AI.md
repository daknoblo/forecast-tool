# AI chat and planning configuration

## Chat with your data

On **Goals**, choose a preset question or write your own. The server sends the
question and a compact fiscal-year summary to the configured AI deployment:
targets, capacity, project budgets and aggregated booked/forecast hours.
It does not send the raw data file. Chat is read-only and disabled in private
mode; [monthly AI planning](FEATURES.md#monthly-planning) uses a separate
preview/save flow.

Built-in AI prompts follow the selected application language. Saved custom
prompts are retained verbatim and are not translated when the language changes.

## Foundry with Microsoft Entra ID

Set all four variables in `.env` and apply them with `docker compose up -d`:

| Variable | Purpose |
|----------|---------|
| `AZURE_RESOURCE_ID` | Account resource ID: `/subscriptions/<subscription-id>/resourceGroups/<group>/providers/Microsoft.CognitiveServices/accounts/<account>` |
| `AZURE_TENANT_ID` | Entra tenant ID |
| `AZURE_CLIENT_ID` | Application/client ID |
| `AZURE_CLIENT_SECRET` | Application client secret |

Use the **account resource ID**, not a Foundry project URL. It is the anchor:
besides that account, the tool lists **all Azure OpenAI and AI Services accounts
of the same resource group** (Cognitive Services accounts of other kinds, such
as Document Intelligence, are ignored). Chat deployments are therefore found
even if they live in a neighboring account or another region, and deployments
added later work without reconfiguration. No additional variable is needed.
Only Azure public cloud is supported.

Required roles for the service principal:

| Role | Scope | Purpose |
|------|-------|---------|
| Reader | the resource group | list the accounts of the group and read their endpoints and deployments |
| Cognitive Services OpenAI User | every account used for chat | inference |

Without *Reader* on the resource group only the configured (anchor) account is
used and Settings show a warning. If a single account cannot be read, the
other accounts and the last known data of that account stay usable; the
warning names the account. Discovery reads at most four accounts in parallel,
retries transient errors and follows paging links only within the same ARM
path, so the bearer token never reaches another host.

Under **Settings → AI endpoint**, select a discovered chat deployment; each
entry names its account (for example `gpt-6.3-astra · ddf6-foundry-pl`), since
the same deployment name can exist in several accounts. The selection stores
the account name and the deployment name. **The request goes to the endpoint of
the account that holds the selected deployment**, with the Cognitive Services
token scope. Selections saved without an account (older data) resolve to the
configured account, otherwise to the only account with that name.
**Reload deployments** refreshes the catalog; otherwise it is cached for five
minutes. The selected deployment auto-saves.

Known chat models include GPT-4.x, GPT-5.x (up to GPT-5.6 Sol/Terra/Luna),
GPT-6 / 6.2 / 6.3 Astra and the o-series. Reasoning models (GPT-5 and later,
o-series) are called with `max_completion_tokens` and without a temperature;
Pro, Codex, batch, audio and image models are excluded.

Any non-empty Foundry variable enables identity mode. Incomplete configuration,
discovery failures and authentication errors do **not** fall back to an API key
or a manually configured endpoint. Tokens and discovery catalogs are not saved
in the data file.

## Manual API-key mode

Leave all four Foundry variables unset. Under **Settings → AI endpoint**, set:

| Field | Example |
|-------|---------|
| Endpoint URL | `https://my-resource.openai.azure.com` or `https://my-resource.services.ai.azure.com/openai/v1` |
| Deployment | `model-router` |
| API version | `2024-10-21` (classic API only; omitted for v1) |

Set `FORECAST_AI_API_KEY` in `.env` and enable its Compose environment entry
as described under [Configuration](DEPLOYMENT.md#configuration). The key is
never saved in `data.json`. Both classic and OpenAI v1 endpoint formats are
supported.
