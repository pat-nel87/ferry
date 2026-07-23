# Ferry router daemon

`ferryd` classifies each chat request into one of `local`, `base`, or `premium`
and returns a decision. It never proxies traffic; the VS Code extension does all
dispatch. `ferry` is the companion CLI for building and validating route
centroids and reading decision stats.

Classification is two tiers:

- **Tier 0**: deterministic rules (free, no network). Large context goes
  straight to `premium`; tool-bearing requests never go `local`; short cheap
  queries become `local` candidates.
- **Tier 1**: cosine similarity of the message embedding against per-route
  centroids, embedded via an OpenAI-compatible backend (the UNO Q in the
  reference deployment). Skipped automatically when the backend is unreachable.

Every failure mode fails open: if centroids are missing, the backend is down, or
the deadline is exceeded, the daemon returns the default route with HTTP 200. It
never returns 5xx for a classification problem.

## Build

```
make build-router          # cross-compiles into ../dist for darwin and linux
# or, for the host only:
cd router && go build ./cmd/ferryd && go build ./cmd/ferry
```

## Configure

Copy `config.example.yaml` to `config.yaml` and edit. Every field has a built-in
default; the one you must set for tier 1 is `embedding.endpoint`. With no
endpoint, the daemon serves tier 0 plus the default route only.

```
ferryd -config config.yaml
```

The daemon listens on `127.0.0.1:7893`. Endpoints:

- `POST /v1/route` returns a routing decision within a 250ms internal deadline.
- `POST /v1/decisions` is the fire-and-forget telemetry sink (returns 202).
- `GET /v1/health` reports daemon status and the last background embed probe.

## Build centroids

Centroids are only valid for the exact examples and embedding model that built
them. After editing `routes.yaml`, rebuild and reload:

```
ferry build    -config config.yaml    # writes centroids.json
ferry validate -config config.yaml    # leave-one-out confusion matrix
ferry stats    -config config.yaml    # summary of the decision log
```

Reload centroids into a running daemon without downtime by sending SIGHUP.

## Run as a launchd user agent (macOS)

The expected deployment is a launchd user agent on the Mac alongside VS Code.
Edit the absolute paths in `launchd/com.ferry.ferryd.plist` (launchd does not
expand `~`), then:

```
cp router/launchd/com.ferry.ferryd.plist ~/Library/LaunchAgents/
launchctl load   ~/Library/LaunchAgents/com.ferry.ferryd.plist   # start, enable at login
launchctl unload ~/Library/LaunchAgents/com.ferry.ferryd.plist   # stop, disable
launchctl kickstart -k gui/$(id -u)/com.ferry.ferryd            # restart
launchctl kill HUP  gui/$(id -u)/com.ferry.ferryd               # reload centroids
```

## Test

```
make test-router                       # unit tests, no network
make test-live                         # adds the golden set against a live board
```

The live golden test needs `UNOQ_LIVE=1` and `FERRY_EMBED_ENDPOINT` set to the
embeddings backend base URL.
