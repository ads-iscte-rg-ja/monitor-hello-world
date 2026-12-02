# Monitor hello-world

A small example application using the [Go SDK](../monitor-go-sdk/README.md).
It sends sample logs and a recovered panic to the agent on its host,
[remote](../monitor-remote/README.md), through the agent's local API; remote
stores them and delivers them to central. It also shows failure detection: each
run opens a client with `monitorsdk.Open` and ends with `Close`, and two
scenarios die without reporting, for remote to detect.

## Setup

- Use **Go 1.26+**. No C compiler or CGO is needed.
- The SDK is the published module `github.com/ads-iscte-rg-ja/monitor-go-sdk`
  (pinned in `go.mod`). To try unreleased SDK changes, create a local `go.work`
  with `../monitor-platform/scripts/go-work.sh`.
- Start remote first. While it is down, the SDK keeps the records in memory and
  this short-lived program reports, when it ends, how many it could not deliver.

## Run

From `monitor-hello-world/`, point the example at remote's agent socket (its
`AGENT_SOCKET`):

```sh
export MONITOR_AGENT_SOCKET=../monitor-remote/monitor-agent.sock
go run . -scenario logs
```

Repeat the log set or try a recovered panic:

```sh
go run . -scenario logs -count 10
go run . -scenario panic
```

Or die without reporting (ADR-0024):

```sh
go run . -scenario crash   # central gets PANIC "application crashed: ..."
go run . -scenario kill    # central gets CRITICAL "application instance lost: ..."
```

| Option | Meaning |
| --- | --- |
| `-socket` | Agent socket; overrides `MONITOR_AGENT_SOCKET` |
| `-scenario logs` | Send one record at each level: INFO, WARN, ERROR, CRITICAL, PANIC |
| `-scenario panic` | Recover an intentional panic and send its stack trace |
| `-scenario crash` | Panic in a goroutine without recovering; the process dies |
| `-scenario kill` | Send `SIGKILL` to itself; the process dies |
| `-count` | Repeat the log set, from 1 to 1000; default 1 |

The program reads environment variables and flags; it **does not load `.env`**.
No central URL or API key is required.

A successful run means remote stored the records. Check central's `/errors` page
for application **hello-world**, environment **testing**.
