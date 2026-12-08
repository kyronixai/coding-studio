# Kyronix Coding Studio

Desktop AI coding IDE built with **Go**, **Wails v3**, **Kyronix Runtime & Executor SDKs**, and a **Lexical**-powered frontend.

## Architecture

```text
coding-studio/
├── backend/                 # Go HTTP/WebSocket backend (runtime-go, auth, sessions, chat)
│   ├── cmd/server/          # Server entrypoint
│   ├── internal/            # Handlers, config, auth, storage
│   └── .env.example         # Backend environment variable template
└── desktop/                 # Wails v3 desktop application (executor-go + workspace tools)
    ├── frontend/            # Frontend assets (dist/, lexical-entry.js, package.json)
    ├── internal/            # Desktop service, workspace file/tool execution
    └── main.go              # Desktop app entrypoint
```

## Prerequisites

- **Go** `1.26+`
- **Node.js** `18+` and **pnpm** (for frontend Lexical bundle updates)

## Getting Started

### 1. Backend

```bash
cd backend
cp .env.example .env
# Edit .env with your GitHub OAuth credentials, SESSION_SECRET, and KYRONIX_* settings
go run ./cmd/server
```

### 2. Desktop App

```bash
cd desktop
go run .
```

To build the desktop executable:

```bash
cd desktop
go build -o coding-studio-desktop.exe .
```

### 3. Frontend Bundle (Optional)

If you modify `desktop/frontend/lexical-entry.js`:

```bash
cd desktop/frontend
pnpm install
```

## Testing

Run Go tests in either module:

```bash
cd backend && go test ./...
cd desktop && go test ./...
```
