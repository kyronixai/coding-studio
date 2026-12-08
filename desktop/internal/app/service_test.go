package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kyronixai/executor-go"
)

func TestDesktopServicePermissionResumesLoop(t *testing.T) {
	var (
		wsMu   sync.Mutex
		wsConn *websocket.Conn
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ws":
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Logf("ws accept err: %v", err)
				return
			}
			wsMu.Lock()
			wsConn = c
			wsMu.Unlock()
			<-r.Context().Done()
		case "/api/chat/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)

			// Turn 1: send token + dispatch KML over WS
			_, _ = w.Write([]byte(`data: {"token":"Checking files..."}` + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}

			wsMu.Lock()
			c := wsConn
			wsMu.Unlock()
			if c == nil {
				t.Errorf("expected wsConn")
				return
			}

			reqPayload, _ := json.Marshal(map[string]any{
				"type":        "kml_request",
				"executionId": "exec_1",
				"kmlResponse": `<tool name="terminal"><command>echo hello_perm</command></tool>`,
			})
			if err := c.Write(r.Context(), websocket.MessageText, reqPayload); err != nil {
				t.Errorf("ws write err: %v", err)
				return
			}

			// Wait for kml_result
			_, msgBytes, err := c.Read(r.Context())
			if err != nil {
				t.Errorf("ws read err: %v", err)
				return
			}
			var resMsg struct {
				Type    string                   `json:"type"`
				Results []executor.ExecutionResult `json:"results"`
			}
			_ = json.Unmarshal(msgBytes, &resMsg)

			// Turn 2: stream follow-up after tool execution
			_, _ = w.Write([]byte(`data: {"token":"File created after permission."}` + "\n\n"))
			_, _ = w.Write([]byte(`data: {"type":"done"}` + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := NewStudioService(srv.URL)
	svc.mu.Lock()
	svc.sessionToken = "tok"
	svc.workspaceDir = t.TempDir()
	svc.mu.Unlock()
	svc.ensureExecutorWS()

	if !svc.wsConnected {
		t.Fatalf("expected wsConnected = true")
	}

	// Start local-api server
	mux := http.NewServeMux()
	mux.HandleFunc("/local-api/chat/send", svc.httpSendMessage)
	mux.HandleFunc("/local-api/permission/respond", svc.httpPermissionRespond)
	localSrv := httptest.NewServer(mux)
	defer localSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, localSrv.URL+"/local-api/chat/send", bytes.NewBufferString(`{"sessionId":"s1","input":"create file"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("httpSendMessage failed: %v", err)
	}
	defer resp.Body.Close()

	var events []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		events = append(events, line)
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var evt struct {
			Type    string `json:"type"`
			Request *struct {
				RequestID string `json:"requestId"`
			} `json:"request"`
		}
		if json.Unmarshal([]byte(raw), &evt) == nil && evt.Type == "permission" && evt.Request != nil {
			go func(reqID string) {
				time.Sleep(50 * time.Millisecond)
				pReq, _ := http.NewRequest(http.MethodPost, localSrv.URL+"/local-api/permission/respond",
					bytes.NewBufferString(`{"requestId":"`+reqID+`","decision":"allow_once"}`))
				pResp, pErr := http.DefaultClient.Do(pReq)
				if pErr != nil {
					t.Errorf("permission respond err: %v", pErr)
					return
				}
				pResp.Body.Close()
			}(evt.Request.RequestID)
		}
	}

	joined := strings.Join(events, "\n")
	t.Logf("SSE events:\n%s", joined)
	if !strings.Contains(joined, `"type":"tools"`) {
		t.Fatalf("expected tools event after permission approval")
	}
	if !strings.Contains(joined, `File created after permission.`) {
		t.Fatalf("expected turn 2 token after permission approval")
	}
}
