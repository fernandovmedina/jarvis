# Architecture

One home server runs two separate systems: the assistant (Hermes Agent) and the
pipeline that shows GitHub activity on the portfolio.

```mermaid
flowchart LR
  owner["Owner<br/>Telegram"]
  llm["DeepSeek API"]
  github["GitHub"]
  google["Google Workspace"]
  site["Portfolio<br/>fervzqz.tech"]
  cf["Cloudflare"]

  subgraph server["Home server, Fedora"]
    subgraph assistant["Assistant"]
      hermes["Hermes gateway<br/>systemd user unit"]
      files[("Rules, skills<br/>and memory")]
      piper["Piper<br/>text to speech"]
      term["jarvis-term<br/>Rust dashboard"]
    end
    subgraph pipeline["github-activity, Docker Compose"]
      tunnel["cloudflared"]
      go["Go server<br/>receiver and API"]
      db[("PostgreSQL 17")]
    end
  end

  owner <--> hermes
  hermes <--> llm
  hermes <--> files
  hermes --> piper
  hermes -->|MCP and gh| github
  hermes -->|OAuth| google
  term -.->|reads logs and sessions| hermes

  github -->|signed webhook| cf
  site -->|GET /v1/activity| cf
  tunnel -->|outbound connection| cf
  tunnel --> go
  go <--> db
```

## From a push to the portfolio

```mermaid
sequenceDiagram
  participant G as GitHub
  participant T as Cloudflare Tunnel
  participant R as Go receiver
  participant D as PostgreSQL
  participant A as Go API
  participant P as Portfolio

  G->>T: push or pull_request event
  T->>R: POST /webhooks/github
  R->>R: Verify signature
  R->>R: Keep only safe fields
  R->>D: Save (a repeated delivery changes nothing)
  P->>T: GET /v1/activity
  T->>A: Forward
  A->>D: Read the public view
  A-->>P: Latest activity
```

## Main decisions

- No open ports. The server opens the tunnel outwards. The containers
  publish no ports and the router forwards none.
- Privacy before storage. Details of private repositories are removed in
  memory. A database constraint and a read-only role repeat the rule.
- Split networks. The tunnel container cannot reach the database, and the
  database has no route to the internet.
- The two systems are independent. No language model takes part in the
  pipeline.
