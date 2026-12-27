# quickpod-cli

Go CLI for the user-facing QuickPod GPU and CPU platform APIs.

Scope:
- Uses only `quickpod-api` read-only routes and user-safe `quickpod-update-api` routes.
- Excludes internal operational endpoints such as ad hoc pod lifecycle routes and machine reset routes.
- Focuses on discovery, pods, pod clusters, serverless endpoints, templates, machines, storage volumes, account workflows, host stores, and 2FA.

Base API:
- Default base URL: `https://api.quickpod.org`

## Features

- Search rentable or occupied GPU and CPU offers
- Inspect public catalog data like GPU types, pricing, distribution, locations, and host stores
- Sign in with an API key, store it locally, and inspect the authenticated profile
- List, create, reset, rename, start, stop, restart, destroy, and inspect pods, with `get` and `--wide` views
- List, create, scale, inspect, and operate pod clusters and cluster services
- List, create, inspect, update, delete, and tail logs for serverless endpoints
- List and manage templates, including community toggles
- List machines, inspect contracts, update host listing settings, and use `get` and `--wide` views
- List storage regions and servers; create, list, inspect and delete encrypted network volumes
- View account metrics, transactions, affiliations, audit history, and host earnings
- Manage 2FA with email or TOTP flows

## Build

```bash
go mod tidy
go build -o quickpod
```

## GitHub Releases

The repository is set up to publish release binaries to GitHub Releases.

One-line installer for the latest release:

```bash
curl -fsSL https://raw.githubusercontent.com/quickpod/quickpod-cli/main/install.sh | sh
```

If you run the installer from a local checkout before the first GitHub release exists, it falls back to building from source with `go build` and installs that binary instead.

If the GitHub repository or release assets are private, pass a token with repo access:

```bash
curl -fsSL https://raw.githubusercontent.com/quickpod/quickpod-cli/main/install.sh | GITHUB_TOKEN=YOUR_TOKEN sh
```

Install a specific version:

```bash
curl -fsSL https://raw.githubusercontent.com/quickpod/quickpod-cli/main/install.sh | VERSION=v0.1.0 sh
```

Install into a custom directory:

```bash
curl -fsSL https://raw.githubusercontent.com/quickpod/quickpod-cli/main/install.sh | INSTALL_DIR=$HOME/.local/bin sh
```

Dry-run the installer to inspect the resolved asset URL:

```bash
curl -fsSL https://raw.githubusercontent.com/quickpod/quickpod-cli/main/install.sh | VERSION=v0.1.0 DRY_RUN=1 sh
```

Release process:

```bash
git tag v0.1.0
git push origin v0.1.0
```

That tag triggers the GitHub Actions release workflow, which builds and attaches archives for:
- Linux amd64
- Linux arm64
- macOS amd64
- macOS arm64
- Windows amd64

Each release includes SHA256 checksum files alongside the archives.

Download and install the latest Linux amd64 release example:

```bash
VERSION=v0.6.5
curl -L -o quickpod-cli.tar.gz "https://github.com/quickpod/quickpod-cli/releases/download/${VERSION}/quickpod-cli_${VERSION#v}_linux_amd64.tar.gz"
tar -xzf quickpod-cli.tar.gz
chmod +x quickpod-cli
sudo mv quickpod-cli /usr/local/bin/quickpod-cli
sudo ln -sf quickpod-cli /usr/local/bin/quickpod
```

The program file is `quickpod-cli`; the examples here and the program's help use the short name `quickpod`. The installer creates that name as a link next to it (it never replaces a different `quickpod` that is already there). On Windows, use `quickpod-cli.exe` where the examples say `quickpod`, or rename the file.

Version scheme:
- Tagged or release builds should use semantic versions such as `v0.1.0`, `v0.1.1`, `v0.2.0`.
- Local untagged builds default to `v0.1.0-dev+<commit>` and append `.dirty` when built from a modified worktree.
- `quickpod version --verbose` prints the version plus commit and build timestamp when available.

Release build example:

```bash
VERSION=v0.1.0
COMMIT=$(git rev-parse --short HEAD)
BUILD_DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)

go build \
	-ldflags "-X quickpod-cli/internal/version.Version=${VERSION} -X quickpod-cli/internal/version.Commit=${COMMIT} -X quickpod-cli/internal/version.BuildDate=${BUILD_DATE}" \
	-o quickpod
```

## Authentication

The CLI stores its auth credential in:

```text
~/.config/quickpod-cli/config.json
```

The file is written with permissions `0600`. The credential is normally a secure API key
beginning with `qpk_`, stored by `quickpod auth login`. A bearer token stored by an older
CLI version (password login) keeps working until it expires; then sign in again with an API key.

You can also override runtime settings with environment variables:

```bash
export QUICKPOD_BASE_URL=https://api.quickpod.org
export QUICKPOD_TOKEN=...
export QUICKPOD_API_KEY=qpk_...
export QUICKPOD_OUTPUT=json
```

If both `QUICKPOD_TOKEN` and `QUICKPOD_API_KEY` are set, the API key wins.

## Quick Start

The CLI signs in with an API key. Password login was removed: console logins now need a
browser verification challenge (captcha), which a terminal cannot complete.

1. Open the QuickPod console at https://console.quickpod.io and go to
   **Settings > Keys > Secure API Keys**
   ([direct link](https://console.quickpod.io/settings?tab=keys)).
2. Click **Create API key**, choose the scopes you need, and copy the key (it starts with
   `qpk_` and is shown only once).
3. Sign in:

```bash
./quickpod auth login                      # prompts for the key (hidden input)
./quickpod auth login --api-key qpk_...    # or pass it as a flag
QUICKPOD_API_KEY=qpk_... ./quickpod auth login
```

The key is checked against the API (`GET /update/auth/me` with `X-API-Key`) before it is saved;
a rejected key is never stored. Commands outside the key's scopes are refused by the API.

Sign-up, password reset or change, and e-mail verification also need the captcha, so do them in
the console at https://console.quickpod.io (`quickpod auth signup` and
`quickpod account reverify-email` print this hint).

Google OAuth login:

```bash
./quickpod auth google --print-auth-url --client-id YOUR_GOOGLE_CLIENT_ID --redirect-uri https://your.app/callback
./quickpod auth google --code YOUR_CODE --redirect-uri https://your.app/callback
```

GitHub OAuth login:

```bash
./quickpod auth github --print-auth-url --client-id YOUR_GITHUB_CLIENT_ID --redirect-uri https://your.app/callback
./quickpod auth github --code YOUR_CODE --redirect-uri https://your.app/callback
```

If the OAuth identity does not exist yet, the CLI handles the backend `signup_required` flow and prompts for `user` or `host` when needed.
OAuth login also handles two-factor challenges (`--two-factor-code`, or a prompt).

Store an existing bearer token (no validation):

```bash
./quickpod auth set-token --value "$QUICKPOD_TOKEN"
```

Store an existing secure API key without validating it:

```bash
./quickpod auth set-api-key --value "$QUICKPOD_API_KEY"
```

You can also pass a credential per invocation:

```bash
./quickpod --token "$QUICKPOD_TOKEN" auth me
./quickpod --api-key "$QUICKPOD_API_KEY" auth me
```

Check your profile:

```bash
./quickpod auth me
```

Use a secure API key against mixed-auth read-only routes:

```bash
./quickpod --api-key "$QUICKPOD_API_KEY" auth me
./quickpod --api-key "$QUICKPOD_API_KEY" pods list --kind gpu
./quickpod --api-key "$QUICKPOD_API_KEY" templates list --scope my --kind gpu
```

Search GPU offers:

```bash
./quickpod search gpu --type A100 --max-hourly 2.5 --verified-only
./quickpod search gpu --sort reliability --desc --limit 10
```

Search CPU offers:

```bash
./quickpod search cpu --max-hourly 0.25 --min-count 8
```

List your pods:

```bash
./quickpod pods list --kind gpu
./quickpod pods list --kind cpu
./quickpod pods get --kind gpu --pod POD_UUID
./quickpod pods list --kind gpu --wide
./quickpod pods logs --kind gpu --pod POD_UUID
```

Create a GPU pod:

```bash
./quickpod pods create \
	--kind gpu \
	--template TEMPLATE_UUID \
	--offer 12345 \
	--disk 50 \
	--name trainer
```

Create a CPU job:

```bash
./quickpod pods create \
	--kind cpu \
	--job \
	--template TEMPLATE_UUID \
	--offer 12345 \
	--disk 20
```

Create a pod straight from an image, with no template:

```bash
./quickpod pods create \
	--kind gpu \
	--image ghcr.io/owner/image:tag \
	--offer 12345 \
	--disk 100 \
	--port 8675/http \
	-e HF_TOKEN=hf_xxx \
	-e MODE=fast \
	--env-file ./pod.env
```

- `--image` takes the place of `--template` (one or the other). The pod runs a public image with the image's own entrypoint. Private registries still need a template.
- `--port` / `-p` is repeatable: `8080`, `8080/http`, `8080/udp` or `8080:8080`. Each port gets a public port from the pod's range; inside the pod `QUICKPOD_PORT_<port>` holds it.
- `--env` / `-e NAME=value` is repeatable, and `--env-file` reads `NAME=value` lines (`#` starts a comment). Values are sent exactly as given: spaces, quotes, `$` and backslashes are fine. A value cannot contain a line break. A variable given with `-e` wins over the same name in a file.
- `--port`, `--env` and `--env-file` also work together with `--template`.
- Works for `--kind gpu` and `--kind cpu`, pods and `--job`.

Pod access (ports are private by default) and the pod's SSH key:

```bash
./quickpod pods access show --pod POD_UUID
./quickpod pods access allow --pod POD_UUID                     # the address this request comes from
./quickpod pods access allow --pod POD_UUID --address 203.0.113.7 --hours 8 --note office
./quickpod pods access revoke --pod POD_UUID --address all
./quickpod pods access public --pod POD_UUID --port 46557       # the pod's public port number; --off makes it private again
./quickpod pods access link --pod POD_UUID --port 8080          # the port inside the pod; the link is valid for a minute

./quickpod pods ssh-key --kind gpu --pod POD_UUID --out ~/.ssh/pod.pem
ssh -i ~/.ssh/pod.pem -p PORT USER@HOST                         # the exact line is in `pods access show`
```

- `access allow` lets one public address reach the pod's direct ports (SSH, SFTP, raw TCP); 24 hours unless `--hours` says otherwise.
- `access show` lists each port with its public number and the container port behind it, the allowed addresses and the SSH command.
- `ssh-key` writes the pod's own private key to a file with mode 0600 (existing files are kept unless `--force`). `pods get` no longer prints the key in its table.

Start or stop a pod:

```bash
./quickpod pods stop --kind gpu --pod POD_UUID
./quickpod pods start --kind gpu --pod POD_UUID
```

List public templates:

```bash
./quickpod templates list --scope public --kind gpu
./quickpod templates list --scope community --kind cpu
```

Save a template from flags:

```bash
./quickpod templates save \
	--kind gpu \
	--name my-template \
	--image-path ghcr.io/acme/image:latest \
	--disk-space 30 \
	--public=false
```

Save a template from JSON:

```bash
./quickpod templates save --file ./template.json
```

Machine mode and pause (Windows hosts):

```bash
./quickpod machines rent-mode --machine-id 15501
./quickpod machines rent-mode --machine-id 15501 --set interruptible
./quickpod machines pause --machine-id 15501
./quickpod machines pause --machine-id 15501 --mode until_time --minutes 90
./quickpod machines pause --machine-id 15501 --resume
./quickpod machines pause-settings --machine-id 15501
./quickpod machines pause-settings --machine-id 15501 --resume-idle-minutes 10 --pause-on-apps false
```

`rent-mode` is `interruptible` (interruptible pods only, you can pause at any time) or `on_demand` (rentals and interruptible pods). A pause stops interruptible pods while you use the PC; rentals are never touched. These need an API key with the `machines:read` / `machines:write` scopes.

Privileged pod access is switched off on every machine and can no longer be switched on; `machines privileged` remains only for `--allow false`.

List your machines and contracts:

```bash
./quickpod machines list --kind gpu
./quickpod machines get --kind gpu --id 14717
./quickpod machines contracts
```

Work with pod clusters:

```bash
./quickpod clusters list
./quickpod clusters get --id 12
./quickpod clusters create --file ./cluster.json
./quickpod clusters scale --id 12 --replicas 4 --offer-id 101 --offer-id 102
./quickpod clusters services list --cluster-id 12
```

Size a cluster before creating it, and look after its replicas:

```bash
./quickpod clusters estimate --type GPU --replicas 3 --gpu-type "RTX 4090" --gpu-type "RTX 3090" --max-price 0.5
./quickpod clusters events --id 12
./quickpod clusters replicas restart --cluster-id 12 --replica-id 44     # same machine, disk kept
./quickpod clusters replicas recreate --cluster-id 12 --replica-id 44    # same machine, new pod, disk lost
./quickpod clusters replicas reallocate --cluster-id 12 --replica-id 44  # another machine
./quickpod clusters replicas keep --cluster-id 12 --replica-id 44        # removed last on a scale-down
```

Protect a service address with an access token and choose how requests are spread:

```bash
./quickpod clusters services access --cluster-id 12 --service-id 3 --require-token
./quickpod clusters services access --cluster-id 12 --service-id 3 --load-balancer least_connections --max-connections 1
./quickpod clusters services access --cluster-id 12 --service-id 3 --failure-threshold 3 --restart-after-failures 6 --startup-grace 300
curl -H "QuickPod-Access-Token: qpc_..." https://<service address>/
```

The token is printed once, when it is created or replaced (`--rotate-token`).

Queue requests (jobs) for a cluster. A job waits for a free replica, goes to that replica alone, and its answer is kept for seven days:

```bash
./quickpod clusters jobs create --cluster-id 12 --path /v1/completions --payload '{"prompt":"hello"}'
./quickpod clusters jobs create --cluster-id 12 --path /embed --payload '{"inputs":"hello"}' --header 'Authorization: Bearer app-key'
./quickpod clusters jobs list --cluster-id 12
./quickpod clusters jobs get --cluster-id 12 --job-id 801 --output-only
```

With an API key (`qpk_...`, scopes `pods:read` / `pods:write`) the cluster commands use `/update/api/pod_clusters`.

Work with serverless endpoints:

```bash
./quickpod serverless list
./quickpod serverless get --id 9
./quickpod serverless create --file ./endpoint.json
./quickpod serverless logs --id 9 --limit 25
```

Update a GPU machine listing:

```bash
./quickpod machines update-gpu \
	--machine-id 14717 \
	--listed true \
	--min-gpu 1 \
	--max-duration 24 \
	--storage-cost 0.05 \
	--inet-down-cost 0.00 \
	--gpu-price 101=0.79 \
	--gpu-price 102=0.79
```

List storage servers and volumes:

```bash
./quickpod storage servers
./quickpod storage servers get --id 4
./quickpod storage volumes list
./quickpod storage volumes list --wide
./quickpod storage volumes get --id 42
```

Inspect referral activity and account history:

```bash
./quickpod account affiliations
./quickpod account transactions
./quickpod account audit-log
```

Encrypted network volumes:

```bash
./quickpod storage regions
./quickpod storage volumes create --name datasets --size-gb 100 [--region us|eu]
./quickpod storage volumes list
./quickpod storage volumes delete --id 42

# attach when creating a pod, and at every later start of that pod
./quickpod pods create --kind gpu --image owner/image:tag --offer 12345 --disk 50 --volume-id 42 [--volume-mount-path /workspace/volume]
./quickpod pods start --kind gpu --pod POD_UUID --volume-id 42
```

- A volume's key is made on your computer. QuickPod stores only the key wrapped with your passphrase and **cannot recover it**: if you lose the passphrase, the data is lost.
- The passphrase is read from `--passphrase-file` (`--volume-passphrase-file` on the pod commands), from the `QUICKPOD_VOLUME_PASSPHRASE` environment variable, or asked for with a hidden prompt. It is never a command-line argument. It is used exactly as given (not trimmed) and must have at least 12 characters for a new volume.
- The scheme is the console's (PBKDF2-HMAC-SHA256, 600,000 iterations, AES-256-GCM), so a volume created in the CLI can be attached from the console with the same passphrase, and the other way round.
- Attaching needs an API key with both `storage:read` and `pods:write`.
- A pod created with a volume needs `--volume-id` at every start; without it the start is refused.

2FA flows:

```bash
./quickpod security 2fa-status
./quickpod security enable-email-2fa
./quickpod security setup-totp
./quickpod security enable-totp --code 123456
./quickpod security disable-2fa
```

## One step: `quickpod up`

```bash
# cheapest RTX 4090, your image, stops by itself after 2 hours or before $3 are spent
quickpod up --gpu 4090 --image ghcr.io/owner/image:tag --disk 50 --ttl 2h --max-spend 3

# see what it would rent, rent nothing
quickpod up --gpu A4000 --max-hourly 0.2 --template TEMPLATE_UUID --dry-run
```

`up` picks the cheapest offer that matches (`--gpu`, `--max-hourly`, `--min-vram`, `--gpus`), creates the pod and waits until it runs. The pod gets a stop limit of one hour unless you say otherwise (`--ttl`, `--max-spend`, or `--no-limit`).

## Stop limits

A pod with a stop limit stops by itself: after a time, before a spending cap is reached, or at the earlier of the two.

```bash
quickpod pods create --kind gpu --image owner/app:1 --offer 12345 --disk 50 --ttl 90m --max-spend 5 --wait
quickpod pods limit --pod POD_UUID --ttl 2h          # change it, counted from now
quickpod pods limit --pod POD_UUID --clear           # remove it
quickpod pods wait --pod POD_UUID --for exited --timeout 3h
```

The limit covers the running price. It is checked every five minutes, stopping a pod clears it, and a stopped pod still costs storage until you destroy it.

## Profiles

```bash
quickpod auth login --profile agent --api-key qpk_...
quickpod profiles list
quickpod --profile agent pods list        # or QUICKPOD_PROFILE=agent
quickpod profiles use agent
```

## For AI agents: `quickpod mcp`

`quickpod mcp` is a Model Context Protocol server: it gives an AI agent QuickPod as tools.

```bash
# 1. create an agent key in the console (Settings > Keys): a key with a daily budget and a pod maximum
quickpod auth login --profile agent --api-key qpk_...
# 2. add it to your agent
claude mcp add quickpod -- quickpod --profile agent mcp
```

For clients configured by file:

```json
{ "mcpServers": { "quickpod": { "command": "quickpod", "args": ["--profile", "agent", "mcp"] } } }
```

| Tool | What it does |
| --- | --- |
| `quickpod_guide` | The operating guide: the pod life cycle step by step, choosing offers, templates, states, access, logs, limits and cost, jobs, finishing, refusals |
| `quickpod_budget` | What the key may still spend, and how many pods it may run |
| `quickpod_search_offers` | Machines free now, cheapest first; filters for model, price, GPU memory, memory, vCPUs, disk, country, reliability, verified, interruptible |
| `quickpod_list_templates` | Ready-made templates |
| `quickpod_get_template` | One template in full: image, ports, names of its environment variables, suggested disk, readme |
| `quickpod_create_pod` | Rent an offer and start a pod or a job, always with a stop limit |
| `quickpod_list_pods` | The pods of the key, their state and cost |
| `quickpod_pod_logs` | The end of a pod's log |
| `quickpod_pod_access` | A pod's ports, and letting one address reach them for a limited time |
| `quickpod_set_stop_limit` | Change when a pod stops by itself |
| `quickpod_stop_pod` | Stop a pod, keeping its disk |
| `quickpod_destroy_pod` | End the rental and delete the disk |

What an agent cannot do here, by design: run commands in a pod, read SSH keys, start a stopped pod, pass docker options, attach volumes, reserve, or touch machines, storage, payments and the account.

Guardrails:

- **Agent keys.** The server takes agent keys only. QuickPod itself holds such a key to its budget (what its pods cost at most until their stop limits, per 24 hours), its pod maximum and its own pods. `--allow-full-key` also takes an ordinary API key; then no budget applies.
- **A stop limit on every pod**: `--default-ttl` (1h) when the agent names none, `--max-ttl` for the longest it may ask for.
- **A price ceiling**: `--max-hourly 1.5` refuses dearer offers.
- **Untrusted text.** Logs, names and descriptions come from containers, hosts and template authors. They reach the model in fields named `untrusted_*`, with a note that they are data, not instructions.

### Serving many callers: `quickpod mcp serve`

```bash
quickpod mcp serve --listen 127.0.0.1:8765 --client-address-header CF-Connecting-IP
```

The same tools over HTTP: POST one JSON-RPC message to `/mcp`, the answer comes back as JSON. Each request carries its caller's agent key (`Authorization: Bearer qpk_...`). The server keeps no session, stores no key, and logs no key, argument or result. It takes agent keys only, refuses browser origins it was not told about, limits requests per key and per address, and never reads a key from the URL. Run it behind TLS.

#### Sign-in for people (OAuth)

```bash
quickpod mcp serve --listen 0.0.0.0:8765 \
  --oauth-resource https://mcp.quickpod.io/mcp \
  --oauth-authorize-url https://console.quickpod.io/oauth/authorize \
  --oauth-token-url https://api.quickpod.org/update/mcp_oauth/token \
  --oauth-register-url https://api.quickpod.org/update/mcp_oauth/register \
  --oauth-revoke-url https://api.quickpod.org/update/mcp_oauth/revoke
```

With `--oauth-resource` an MCP client that connects without a key is told how a person signs in: the 401 answer names `/.well-known/oauth-protected-resource/mcp`, and `/.well-known/oauth-authorization-server` names the three addresses above. The client registers itself, opens the console's approval page, the account holder chooses a daily budget, a pod maximum and a stop limit, and the client gets an agent key as its access token. That key is listed and revoked on the console's AI Agents page like one made by hand.

The server itself is unchanged by this: it publishes two fixed documents, issues nothing, stores nothing and holds no secret. Pasting an agent key keeps working. Without `--oauth-resource` nothing is announced.

## In the console: the browser build

The terminal in console.quickpod.io is this CLI, built as a WebAssembly module (`GOOS=js GOARCH=wasm`).
It works with the account that is signed in to the console: the page hands its session to each command
(`QUICKPOD_TOKEN`) together with its API address (`QUICKPOD_BASE_URL`). Nothing is stored and no API key is made.

```bash
GOOS=js GOARCH=wasm go build -ldflags "-s -w" -o quickpod.wasm .
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .   # Go 1.23: misc/wasm/wasm_exec.js
```

Every release carries both files as `quickpod-cli_VERSION_js_wasm.tar.gz`; the console pins one release by its checksum.

What the browser build leaves out, because a browser tab has no files, no hidden prompt and nothing to store:

- `auth login`, `auth google`, `auth github`, `auth signup`, `auth logout`, `auth token`, `auth set-token`, `profiles`
- `mcp`, `completion`
- `security` commands that change two-factor authentication (`security 2fa-status` stays)
- `--config`, `--base-url`, `--token`, `--api-key`, `--profile`: refused, so a pasted command can only reach the console's own API with the console's own session
- flags that name a file (`--file`, `--env-file`, `--payload-file`, `--out`, `--passphrase-file`) answer with a plain refusal, and so does a command that needs a volume passphrase

## Output Formats

Default output is table-oriented for interactive use.
Most table commands now include operational identifiers like machine IDs, offer IDs, access ranges, service IDs, and qualification state where those fields are available from the APIs.

Switch to JSON per command:

```bash
./quickpod --output json pods list --kind gpu
```

Or globally:

```bash
export QUICKPOD_OUTPUT=json
```

## Command Groups

- `auth`: API-key login, me, logout, token or API-key handling (sign-up is in the console)
- `search`: rentable and occupied GPU or CPU offers
- `catalog`: public types, pricing, distribution, locations, host stores
- `pods`: list, history, create (from a template or straight from an image, with ports, env and a network volume), reset, lifecycle, rename, port access (`access`), SSH key (`ssh-key`)
- `templates`: list, save, delete, community flag
- `machines`: list, contracts, listing updates, rent mode, pause and auto-pause settings
- `storage`: regions, servers and encrypted network volumes (create, list, get, delete)
- `account`: metrics, history, API key reset (e-mail verification is in the console; account lookups by e-mail were removed, `quickpod account email-check` only prints how to sign in or sign up; contact requests go through the website form at https://quickpod.io/contact, `quickpod account contact` prints the link)
- `security`: 2FA status and setup
- `store`: host store listing and upsert

## Notes

- Webhooks, background backend helpers, and other infrastructure-only routes are intentionally excluded.
- Some endpoints return large JSON payloads; use `--output json` when you need the full response.
- When a stored credential starts with `qpk_`, the CLI automatically sends it as `X-API-Key` and `Authorization: ApiKey ...`; all other credentials are sent as bearer tokens.
