package tooldoor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

const (
	maxRequestBytes   = 256 << 10
	maxResultBytes    = 1 << 20
	maxCallTimeout    = 60 * time.Second
	maxParallelCalls  = 4
	gatewayCallPath   = "/call"
	decisionAllowed   = "allowed"
	decisionRefused   = "refused"
	decisionUnknown   = "unknown_tool"
	decisionOverLimit = "over_limit"
	decisionBadInput  = "bad_request"
)

type Caller interface {
	Call(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, error)
}

type MCPorterCaller struct {
	Binary string
}

func (c MCPorterCaller) Call(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, error) {
	return c.CallWithImages(ctx, server, tool, args, "")
}

func (c MCPorterCaller) CallWithImages(ctx context.Context, server, tool string, args json.RawMessage, imageDir string) (json.RawMessage, error) {
	if c.Binary == "" {
		return nil, errors.New("mcporter not found")
	}
	if !ValidName(server) || !ValidName(tool) {
		return nil, errors.New("invalid tool name")
	}
	timeout := maxCallTimeout
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	argv := []string{"call",
		"--server", server, "--tool", tool,
		"--args", string(args), "--output", "json", "--no-oauth",
		"--timeout", strconv.FormatInt(timeout.Milliseconds(), 10)}
	if imageDir != "" {
		if err := os.MkdirAll(imageDir, 0o700); err != nil {
			return nil, err
		}
		argv = append(argv, "--save-images", imageDir)
	}
	cmd := exec.CommandContext(ctx, c.Binary, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: maxResultBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 4 << 10}
	err := cmd.Run()
	out := bytes.TrimSpace(stdout.Bytes())
	if err != nil {
		message := bytes.TrimSpace(stderr.Bytes())
		if len(message) == 0 {
			message = out
		}
		if len(message) > 600 {
			message = message[:600]
		}
		return nil, fmt.Errorf("tool call failed: %s", string(message))
	}
	if len(out) == 0 {
		return json.RawMessage("null"), nil
	}
	if json.Valid(out) {
		return json.RawMessage(out), nil
	}
	text, _ := json.Marshal(string(out))
	return json.RawMessage(text), nil
}

type CallRecord struct {
	Server     string `json:"server"`
	Tool       string `json:"tool"`
	Decision   string `json:"decision"`
	Reason     string `json:"reason,omitempty"`
	ArgsSHA256 string `json:"args_sha256,omitempty"`
	ArgsBytes  int    `json:"args_bytes"`
	OK         bool   `json:"ok"`
	ErrorClass string `json:"error_class,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	ResultSize int    `json:"result_bytes"`
}

type Gateway struct {
	Catalog  Catalog
	Policy   Policy
	Caller   Caller
	MaxCalls int

	token    string
	listener net.Listener
	server   *http.Server
	slots    chan struct{}
	mu       sync.Mutex
	used     int
	records  []CallRecord
}

type gatewayRequest struct {
	Server string          `json:"server"`
	Tool   string          `json:"tool"`
	Args   json.RawMessage `json:"args"`
}

type gatewayResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func (g *Gateway) Start() error {
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	g.token = hex.EncodeToString(token)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	g.listener = listener
	g.slots = make(chan struct{}, maxParallelCalls)
	if g.MaxCalls <= 0 {
		g.MaxCalls = DefaultMaxCalls
	}
	mux := http.NewServeMux()
	mux.HandleFunc(gatewayCallPath, g.handleCall)
	g.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go g.server.Serve(listener)
	return nil
}

func (g *Gateway) Port() int {
	return g.listener.Addr().(*net.TCPAddr).Port
}

func (g *Gateway) Token() string {
	return g.token
}

func (g *Gateway) Close() {
	if g.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		g.server.Shutdown(ctx)
	}
}

func (g *Gateway) Records() []CallRecord {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]CallRecord(nil), g.records...)
}

func (g *Gateway) record(rec CallRecord) {
	g.mu.Lock()
	g.records = append(g.records, rec)
	g.mu.Unlock()
}

func (g *Gateway) reserve() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used >= g.MaxCalls {
		return false
	}
	g.used++
	return true
}

func (g *Gateway) handleCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGateway(w, http.StatusMethodNotAllowed, gatewayResponse{Error: "POST only"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+g.token)) != 1 {
		writeGateway(w, http.StatusUnauthorized, gatewayResponse{Error: "unauthorized"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
	if err != nil || len(body) > maxRequestBytes {
		g.record(CallRecord{Decision: decisionBadInput, Reason: "request too large or unreadable"})
		writeGateway(w, http.StatusRequestEntityTooLarge, gatewayResponse{Error: "request too large"})
		return
	}
	var req gatewayRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		g.record(CallRecord{Decision: decisionBadInput, Reason: "invalid request"})
		writeGateway(w, http.StatusBadRequest, gatewayResponse{Error: "invalid request"})
		return
	}
	args := req.Args
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	rec := CallRecord{Server: req.Server, Tool: req.Tool, ArgsSHA256: digest(args), ArgsBytes: len(args)}
	if !ValidName(req.Server) || !ValidName(req.Tool) {
		rec.Server, rec.Tool = "", ""
		rec.Decision, rec.Reason = decisionUnknown, "invalid server or tool name"
		g.record(rec)
		writeGateway(w, http.StatusNotFound, gatewayResponse{Error: rec.Reason})
		return
	}
	if !isJSONObject(args) {
		rec.Decision, rec.Reason = decisionBadInput, "args must be a JSON object"
		g.record(rec)
		writeGateway(w, http.StatusBadRequest, gatewayResponse{Error: rec.Reason})
		return
	}
	if _, ok := g.Catalog.Lookup(req.Server, req.Tool); !ok {
		rec.Decision, rec.Reason = decisionUnknown, "not in the tool catalog"
		g.record(rec)
		writeGateway(w, http.StatusNotFound, gatewayResponse{Error: fmt.Sprintf("unknown tool %s.%s: use tools_find", req.Server, req.Tool)})
		return
	}
	decision := g.Policy.Decide(req.Server, req.Tool)
	if !decision.Allowed {
		rec.Decision, rec.Reason = decisionRefused, decision.Reason
		g.record(rec)
		writeGateway(w, http.StatusForbidden, gatewayResponse{Error: fmt.Sprintf("refused %s.%s: %s", req.Server, req.Tool, decision.Reason)})
		return
	}
	if !g.reserve() {
		rec.Decision, rec.Reason = decisionOverLimit, fmt.Sprintf("more than %d calls in one run", g.MaxCalls)
		g.record(rec)
		writeGateway(w, http.StatusTooManyRequests, gatewayResponse{Error: rec.Reason})
		return
	}
	g.slots <- struct{}{}
	defer func() { <-g.slots }()
	rec.Decision, rec.Reason = decisionAllowed, decision.Reason
	ctx, cancel := context.WithTimeout(r.Context(), maxCallTimeout)
	defer cancel()
	started := time.Now()
	result, callErr := g.Caller.Call(ctx, req.Server, req.Tool, args)
	rec.DurationMS = time.Since(started).Milliseconds()
	if callErr != nil {
		rec.ErrorClass = errorClass(ctx, callErr)
		g.record(rec)
		writeGateway(w, http.StatusBadGateway, gatewayResponse{Error: callErr.Error()})
		return
	}
	rec.OK = true
	rec.ResultSize = len(result)
	g.record(rec)
	writeGateway(w, http.StatusOK, gatewayResponse{OK: true, Result: result})
}

func errorClass(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return "cancelled"
	}
	return "tool_error"
}

func isJSONObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

func writeGateway(w http.ResponseWriter, status int, resp gatewayResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(resp)
}

type limitedWriter struct {
	buf       *bytes.Buffer
	max       int
	truncated bool
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	room := w.max - w.buf.Len()
	if room <= 0 {
		w.truncated = w.truncated || len(p) > 0
		return len(p), nil
	}
	if len(p) > room {
		w.buf.Write(p[:room])
		w.truncated = true
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}
